// Drives the wasm build of the OpenZiti golang sdk. All of the zero trust work
// happens in go - this file only wires the page up to the functions the wasm
// module publishes on globalThis.zitiWasm.

const UPDB_KEY = "appetizer.wasm.updb";
const DEFAULT_SERVICE = "reflectService";

const el = (id) => document.getElementById(id);

function storedUpdb() {
  try {
    return JSON.parse(localStorage.getItem(UPDB_KEY)) || null;
  } catch (err) {
    return null;
  }
}

// where to reach the appetizer. Empty means the origin serving this page, which is
// the normal case; ?appetizer= points it at one running elsewhere, which its /meta
// and /sample-updb allow cross origin.
const APPETIZER = (new URLSearchParams(location.search).get("appetizer") || "").replace(/\/$/, "");
const appetizerUrl = (path) => APPETIZER + path;

// an identity name to ask for, passed in the url by the landing page. Without one
// the appetizer generates a random name.
const REQUESTED_NAME = (new URLSearchParams(location.search).get("name") || "").trim();

const state = {
  ready: false,
  // a throwaway username and password. a browser cannot use a certificate
  // identity; OIDC would be the other option, and the one to prefer in production.
  updb: storedUpdb(),
  service: DEFAULT_SERVICE,
  // the controller this browser can reach, which is not necessarily the one sdk
  // clients use. ?ctrl= wins so it can be tried out without a redeploy.
  controller: new URLSearchParams(location.search).get("ctrl") || "",
  connected: false,
  busy: false,
};

function setStep(name, status, detail) {
  const step = el("step-" + name);
  step.classList.remove("working", "done", "failed");
  if (status) {
    step.classList.add(status);
  }
  if (detail !== undefined) {
    el("detail-" + name).textContent = detail;
  }
}

function showError(err) {
  const box = el("error");
  if (!err) {
    box.hidden = true;
    box.textContent = "";
    return;
  }
  box.hidden = false;
  box.textContent = typeof err === "string" ? err : err.message || String(err);
}

function log(line) {
  const pre = el("log");
  const atBottom = pre.scrollTop + pre.clientHeight >= pre.scrollHeight - 20;
  pre.textContent += line + "\n";
  if (atBottom) {
    pre.scrollTop = pre.scrollHeight;
  }
}

function addMessage(kind, who, what) {
  const box = el("messages");
  el("messagesPlaceholder").hidden = true;
  const div = document.createElement("div");
  div.className = "msg " + kind;
  const whoEl = document.createElement("span");
  whoEl.className = "who";
  whoEl.textContent = who;
  const whatEl = document.createElement("span");
  whatEl.className = "what";
  whatEl.textContent = what;
  div.append(whoEl, whatEl);
  box.append(div);
  box.scrollTop = box.scrollHeight;
}

function clearMessages() {
  el("messages").querySelectorAll(".msg").forEach((msg) => msg.remove());
  el("messagesPlaceholder").hidden = false;
}

// Two buttons cover four actions, because the pairs are mutually exclusive: an
// identity is either held or not, a connection is either up or not. The name
// attribute carries the styling, so undoing an action always reads as the quieter
// of the pair.
function updateButtons() {
  const hasIdentity = !!state.updb;
  const blocked = state.busy || !state.ready;

  const identity = el("identityButton");
  identity.textContent = hasIdentity ? "Forget Identity" : "Get an Identity";
  identity.name = hasIdentity ? "dont" : "action";
  // an identity in use by a live connection is not one to throw away
  identity.disabled = blocked || (hasIdentity && state.connected);

  const connection = el("connectionButton");
  connection.textContent = state.connected ? "Disconnect" : "Connect";
  connection.name = state.connected ? "dont" : "action";
  connection.disabled = blocked || (!state.connected && !hasIdentity);

  const message = el("message");
  message.disabled = !state.connected;
  message.placeholder = state.connected ? "Type something to send" : "Connect to send a message";
  el("sendButton").disabled = !state.connected;
}

async function busy(fn) {
  state.busy = true;
  updateButtons();
  showError(null);
  try {
    await fn();
  } catch (err) {
    showError(err);
    log("error: " + (err.message || err));
  } finally {
    state.busy = false;
    updateButtons();
  }
}

// The appetizer server namespaces its services when more than one instance runs
// against the same overlay, and it knows which controller url browsers should be
// pointed at, so ask it for both.
async function readMeta() {
  try {
    const resp = await fetch(appetizerUrl("/meta"));
    const meta = await resp.json();
    if (meta.qualifier) {
      state.service = meta.qualifier + "_" + DEFAULT_SERVICE;
    }
    if (meta.browserController && !state.controller) {
      state.controller = meta.browserController;
    }
  } catch (err) {
    log("could not read /meta, assuming service name " + DEFAULT_SERVICE);
  }

  if (APPETIZER) {
    log("using the appetizer at " + APPETIZER);
  }
  if (state.controller) {
    log("using the controller at " + state.controller);
  } else {
    log("no browser reachable controller configured - set OPENZITI_BROWSER_CTRL on the server, or pass ?ctrl=");
  }
  setStep("connect", null, "will dial " + state.service);
}

async function loadWasm() {
  setStep("wasm", "working", "downloading appetizer.wasm...");
  const go = new Go();
  const source = fetch("appetizer.wasm");

  let instance;
  try {
    if (WebAssembly.instantiateStreaming) {
      instance = (await WebAssembly.instantiateStreaming(source, go.importObject)).instance;
    } else {
      const bytes = await (await source).arrayBuffer();
      instance = (await WebAssembly.instantiate(bytes, go.importObject)).instance;
    }
  } catch (err) {
    setStep("wasm", "failed", "could not load appetizer.wasm - has ./buildWasm.sh been run?");
    throw err;
  }

  // go.run never resolves - the go program parks forever so the functions it
  // exported stay callable
  go.run(instance);

  await waitForWasm();
  zitiWasm.setHandlers({
    onLog: (line) => log(line),
    onMessage: (line) => addMessage("received", "reflect service", line),
    // the reflect server hangs up on idle connections. the go side redials on
    // the next send, so the page stays usable and just says what happened.
    onClose: (reason) => {
      setStep("connect", "working", "connection closed (" + reason + ") - the next message will redial");
      addMessage("system", "connection", "closed: " + reason);
    },
  });

  state.ready = true;
  setStep("wasm", "done", "openziti golang sdk running in this tab");
}

function waitForWasm() {
  return new Promise((resolve, reject) => {
    const started = Date.now();
    const check = () => {
      if (typeof zitiWasm !== "undefined") {
        resolve();
      } else if (Date.now() - started > 15000) {
        reject(new Error("the wasm module did not finish starting up"));
      } else {
        setTimeout(check, 25);
      }
    };
    check();
  });
}

// Asks the appetizer for a throwaway identity that authenticates with a username
// and password. A demo server can mint those on demand with no identity provider
// to configure, which is why the demo uses them.
async function getUpdbCredentials() {
  setStep("identity", "working", REQUESTED_NAME
    ? "asking the appetizer for " + REQUESTED_NAME + "..."
    : "asking the appetizer for a username and password...");

  const query = REQUESTED_NAME ? "?name=" + encodeURIComponent(REQUESTED_NAME) : "";
  const resp = await fetch(appetizerUrl("/sample-updb") + query);
  if (!resp.ok) {
    // the appetizer explains a rejected name in the body, which is worth showing
    const detail = (await resp.text()).trim();
    setStep("identity", "failed", detail || "the appetizer would not create an identity");
    throw new Error(detail || "could not get credentials: HTTP " + resp.status);
  }
  const credentials = await resp.json();

  state.updb = credentials;
  localStorage.setItem(UPDB_KEY, JSON.stringify(credentials));

  log("got username/password credentials for " + credentials.username);
  setStep("identity", "done", identityDetail());
}

function identityDetail() {
  if (!state.updb) {
    return REQUESTED_NAME ? "will ask for " + REQUESTED_NAME : "no identity yet";
  }
  return state.updb.username + " - username/password, stored in this browser";
}

async function connect() {
  setStep("connect", "working", "authenticating and dialing " + state.service + "...");
  let info;
  try {
    info = await zitiWasm.connectWithPassword(
      state.updb.username,
      state.updb.password,
      state.service,
      state.controller
    );
  } catch (err) {
    setStep("connect", "failed", "could not connect - see the error below");
    throw err;
  }
  state.connected = true;
  setStep("connect", "done", "Connected to " + state.controller);
  addMessage("system", "connection", "end to end encrypted connection to " + info.service + " established");

  try {
    const services = await zitiWasm.services();
    log("services available to this identity: " + services.join(", "));
  } catch (err) {
    log("could not list services: " + (err.message || err));
  }
}

async function disconnect() {
  await zitiWasm.disconnect();
  state.connected = false;
  setStep("connect", null, "not connected");
  addMessage("system", "connection", "disconnected");
}

function forgetIdentity() {
  localStorage.removeItem(UPDB_KEY);
  state.updb = null;
  setStep("identity", null, "no identity yet");
  log("identity removed from local storage");
}

// the state is read at click time, so the handlers never need rebinding
el("identityButton").addEventListener("click", () => busy(state.updb ? forgetIdentity : getUpdbCredentials));
el("connectionButton").addEventListener("click", () => busy(state.connected ? disconnect : connect));
// these live inside a <summary>, which would otherwise toggle the pane shut
function onSummaryButton(id, action) {
  el(id).addEventListener("click", (event) => {
    event.preventDefault();
    event.stopPropagation();
    action();
  });
}

onSummaryButton("clearMessagesButton", clearMessages);
onSummaryButton("clearLogButton", () => {
  el("log").textContent = "";
});

el("sendForm").addEventListener("submit", (event) => {
  event.preventDefault();
  const input = el("message");
  const text = input.value;
  if (!text.trim()) {
    return;
  }
  input.value = "";
  addMessage("sent", "you", text);
  busy(async () => {
    await zitiWasm.send(text);
    setStep("connect", "done", "Connected to " + state.controller);
  });
});

(async function boot() {
  setStep("identity", state.updb ? "done" : null, identityDetail());
  await readMeta();
  await busy(loadWasm);
  updateButtons();
})();
