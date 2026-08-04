package manage

import (
	"context"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"github.com/openziti/edge-api/rest_management_api_client"
	"github.com/openziti/edge-api/rest_management_api_client/authenticator"
	"github.com/openziti/edge-api/rest_management_api_client/identity"
	"github.com/openziti/edge-api/rest_management_api_client/service"
	"github.com/openziti/edge-api/rest_management_api_client/service_policy"
	"github.com/openziti/edge-api/rest_model"
	"github.com/openziti/edge-api/rest_util"
	"github.com/openziti/sdk-golang/ziti"
	"github.com/openziti/sdk-golang/ziti/enroll"
	"github.com/sirupsen/logrus"
	"os"
	"time"
)

var CtrlAddress string
var DomainName string //if set, will try to use LetsEncrypt to self-bootstrap TLS. __MUST__ listen on 443 if set
//var DemoInstanceName string //a prefix to use for all objects created by this demo

var client *rest_management_api_client.ZitiEdgeManagement

func init() {
	zitiAdminUsername := os.Getenv("OPENZITI_USER")
	zitiAdminPassword := os.Getenv("OPENZITI_PWD")
	CtrlAddress = os.Getenv("OPENZITI_CTRL")
	DomainName = os.Getenv("OPENZITI_DOMAIN")

	if zitiAdminUsername == "" || zitiAdminPassword == "" || CtrlAddress == "" {
		if zitiAdminUsername == "" {
			logrus.Error("please set the environment variable: OPENZITI_USER")
		}
		if zitiAdminPassword == "" {
			logrus.Error("please set the environment variable: OPENZITI_PWD")
		}
		if CtrlAddress == "" {
			logrus.Error("please set the environment variable: OPENZITI_CTRL")
		}
		logrus.Fatal("cannot continue until these variables are set")
	}

	if DomainName != "" {
		logrus.Infof("domain name is not empty. server will try to bootstrap TLS for domain [%s] on port 443 (required 443)", DomainName)
	}

	caCerts, err := rest_util.GetControllerWellKnownCas(CtrlAddress)
	if err != nil {
		logrus.Fatal(err)
	}
	caPool := x509.NewCertPool()
	for _, ca := range caCerts {
		caPool.AddCert(ca)
	}
	authClient(zitiAdminUsername, zitiAdminPassword, caPool)
	go renewClientAuth(zitiAdminUsername, zitiAdminPassword, caPool)
}

func authClient(zitiAdminUsername string, zitiAdminPassword string, caPool *x509.CertPool) {
	c, err := rest_util.NewEdgeManagementClientWithUpdb(zitiAdminUsername, zitiAdminPassword, CtrlAddress, caPool)
	if err != nil {
		logrus.Fatal(err)
	}
	client = c
}

func renewClientAuth(zitiAdminUsername string, zitiAdminPassword string, caPool *x509.CertPool) {
	for range time.Tick(time.Minute * 20) {
		//keep the client alive and logged in
		authClient(zitiAdminUsername, zitiAdminPassword, caPool)
	}
}

func FindIdentityDetail(identityID string) *rest_model.DetailIdentityEnvelope {
	// Retrieve and return the JWT token for the given identity ID
	params := &identity.DetailIdentityParams{
		Context: context.Background(),
		ID:      identityID,
	}
	params.SetTimeout(30 * time.Second)
	resp, err := client.Identity.DetailIdentity(params, nil)
	if err != nil {
		logrus.Fatal(err)
	}
	return resp.GetPayload()
}

func FindIdentity(identityName string) string {
	searchParam := identity.NewListIdentitiesParams()
	filter := "name = \"" + identityName + "\""
	searchParam.Filter = &filter
	id, err := client.Identity.ListIdentities(searchParam, nil)
	if err != nil {
		fmt.Println(err)
	}
	if id != nil && len(id.Payload.Data) == 0 {
		return ""
	}
	return *id.Payload.Data[0].ID
}

func DeleteIdentity(identityName string) {
	id := FindIdentity(identityName)
	if id == "" {
		return
	}
	// logic to delete reflect-server
	deleteParams := &identity.DeleteIdentityParams{
		ID: id,
	}
	deleteParams.SetTimeout(30 * time.Second)
	_, err := client.Identity.DeleteIdentity(deleteParams, nil)
	if err != nil {
		fmt.Println(err)
	}
}

func FindService(serviceName string) string {
	searchParam := service.NewListServicesParams()
	filter := "name=\"" + serviceName + "\""
	searchParam.Filter = &filter

	id, err := client.Service.ListServices(searchParam, nil)
	if err != nil {
		fmt.Println(err)
	}
	if id != nil && len(id.Payload.Data) == 0 {
		return ""
	}
	return *id.Payload.Data[0].ID
}

func DeleteService(serviceName string) {
	id := FindService(serviceName)
	if id == "" {
		return
	}

	deleteParams := &service.DeleteServiceParams{
		ID: id,
	}
	deleteParams.SetTimeout(30 * time.Second)
	_, err := client.Service.DeleteService(deleteParams, nil)
	if err != nil {
		fmt.Println(err)
	}
}

func FindServicePolicy(servicePolicyName string) string {
	searchParam := service_policy.NewListServicePoliciesParams()
	filter := "name=\"" + servicePolicyName + "\""
	searchParam.Filter = &filter

	id, err := client.ServicePolicy.ListServicePolicies(searchParam, nil)
	if err != nil {
		fmt.Println(err)
	}
	if id != nil && len(id.Payload.Data) == 0 {
		return ""
	}
	return *id.Payload.Data[0].ID
}

func DeleteServicePolicy(servicePolicyName string) {
	id := FindServicePolicy(servicePolicyName)
	if id == "" {
		return
	}

	deleteParams := &service_policy.DeleteServicePolicyParams{
		ID: id,
	}
	deleteParams.SetTimeout(30 * time.Second)
	_, err := client.ServicePolicy.DeleteServicePolicy(deleteParams, nil)
	if err != nil {
		fmt.Println(err)
	}
}

func CreateService(serviceName string, attribute string) {
	found := FindService(serviceName)
	if found != "" {
		logrus.Infof("service exists. not recreating service: %s", serviceName)
		return
	}
	encryptOn := true
	serviceCreate := &rest_model.ServiceCreate{
		EncryptionRequired: &encryptOn,
		Name:               &serviceName,
		RoleAttributes:     rest_model.Roles{attribute},
	}
	serviceParams := &service.CreateServiceParams{
		Service: serviceCreate,
		Context: context.Background(),
	}
	serviceParams.SetTimeout(30 * time.Second)
	_, err := client.Service.CreateService(serviceParams, nil)
	if err != nil {
		fmt.Println(err)
		logrus.Fatal("failed to create " + serviceName + " service")
	}
}

func CreateIdentity(identType rest_model.IdentityType, identityName string, attributes *rest_model.Attributes) *identity.CreateIdentityCreated {
	ident, err := createIdentity(identType, identityName, attributes, &rest_model.IdentityCreateEnrollment{Ott: true})
	if err != nil {
		fmt.Println(err)
		logrus.Fatal("failed to create the identity")
	}

	return ident
}

// CreateUpdbIdentity creates an identity that authenticates with a username and
// password instead of a certificate, and returns the credentials.
//
// This exists for the browser client. OpenZiti certificate authentication is
// mutual TLS, and no JavaScript api can attach a client certificate to a request,
// so a page has no way to use a certificate identity no matter how it was
// enrolled. A username and password go over in the request body, which a browser
// can do.
//
// The identity is created with no enrollment at all - the authenticator is
// attached directly, so there is no second round trip for the caller and no
// unused enrollment left lying around.
func CreateUpdbIdentity(identType rest_model.IdentityType, identityName string, attributes *rest_model.Attributes) (string, string, error) {
	ident, err := createIdentity(identType, identityName, attributes, nil)
	if err != nil {
		return "", "", fmt.Errorf("failed to create the identity %s: %w", identityName, err)
	}

	password, err := generatePassword()
	if err != nil {
		return "", "", err
	}

	method := "updb"
	identityId := ident.Payload.Data.ID
	p := authenticator.NewCreateAuthenticatorParams()
	p.Authenticator = &rest_model.AuthenticatorCreate{
		IdentityID: &identityId,
		Method:     &method,
		Username:   identityName,
		Password:   password,
	}
	p.SetTimeout(30 * time.Second)

	if _, err := client.Authenticator.CreateAuthenticator(p, nil); err != nil {
		// the identity is useless without an authenticator, so don't leave it behind
		DeleteIdentity(identityName)
		return "", "", fmt.Errorf("failed to create a username/password authenticator for %s: %w", identityName, err)
	}

	logrus.Infof("created identity %s with a username/password authenticator", identityName)
	return identityName, password, nil
}

func createIdentity(identType rest_model.IdentityType, identityName string, attributes *rest_model.Attributes, enrollment *rest_model.IdentityCreateEnrollment) (*identity.CreateIdentityCreated, error) {
	var isAdmin bool
	i := &rest_model.IdentityCreate{
		Enrollment:                enrollment,
		IsAdmin:                   &isAdmin,
		Name:                      &identityName,
		RoleAttributes:            attributes,
		ServiceHostingCosts:       nil,
		ServiceHostingPrecedences: nil,
		Tags:                      nil,
		Type:                      &identType,
	}
	p := identity.NewCreateIdentityParams()
	p.Identity = i

	return client.Identity.CreateIdentity(p, nil)
}

// generatePassword makes a throwaway password for a demo identity. These are
// handed to whoever asks, so they only need to be unguessable, not memorable.
func generatePassword() (string, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("could not generate a password: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func EnrollIdentity(identityName string) *ziti.Config {
	identityID := FindIdentity(identityName)
	if identityID == "" {
		logrus.Fatal("identityID cant be found")
		return nil
	}

	params := &identity.DetailIdentityParams{
		Context: context.Background(),
		ID:      identityID,
	}
	params.SetTimeout(30 * time.Second)

	resp, err := client.Identity.DetailIdentity(params, nil)
	if err != nil {
		logrus.Fatal(err)
	}

	tkn, _, err := enroll.ParseToken(resp.GetPayload().Data.Enrollment.Ott.JWT)
	if err != nil {
		logrus.Fatal(err)
	}

	flags := enroll.EnrollmentFlags{
		Token:  tkn,
		KeyAlg: "RSA",
	}

	conf, err := enroll.Enroll(flags)
	if err != nil {
		logrus.Fatal(err)
	}

	return conf
}

func CreateServicePolicy(name string, servType rest_model.DialBind, identityRoles rest_model.Roles, serviceRoles rest_model.Roles) {
	found := FindServicePolicy(name)
	if found != "" {
		logrus.Infof("servicePolicy exists. not recreating policy: %s", name)
		return
	}
	defaultSemantic := rest_model.SemanticAllOf
	servicePolicy := &rest_model.ServicePolicyCreate{
		IdentityRoles: identityRoles,
		Name:          &name,
		Semantic:      &defaultSemantic,
		ServiceRoles:  serviceRoles,
		Type:          &servType,
	}
	params := &service_policy.CreateServicePolicyParams{
		Policy:  servicePolicy,
		Context: context.Background(),
	}
	params.SetTimeout(30 * time.Second)
	_, err := client.ServicePolicy.CreateServicePolicy(params, nil)
	if err != nil {
		fmt.Println(err)
		logrus.Fatal("failed to create the " + name + " service policy")
	}
}
