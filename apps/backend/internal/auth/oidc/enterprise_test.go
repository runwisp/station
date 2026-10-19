package oidc

import "testing"

func TestEnterpriseIssuer(t *testing.T) {
	for issuer, want := range map[string]bool{
		"https://login.microsoftonline.com/72f988bf-86f1-41af-91ab-2d7cd011db47/v2.0": true,
		"https://sts.windows.net/72f988bf-86f1-41af-91ab-2d7cd011db47/":               true,
		"https://login.microsoftonline.us/72f988bf-86f1-41af-91ab-2d7cd011db47/v2.0":  true,
		"https://login.microsoftonline.com/9188040d-6c67-4c5b-b112-36a304b66dad/v2.0": false,
		"https://contoso.b2clogin.com/72f988bf-86f1-41af-91ab-2d7cd011db47/v2.0/":     false,
		"https://contoso.okta-emea.com":                                               true,
		"https://openam-contoso.forgeblocks.com/am/oauth2/realms/root/realms/alpha":   true,
		"https://identity.oraclecloud.com/":                                           true,
		"https://contoso.accounts.cloud.sap":                                          true,
		"https://contoso.ice.ibmcloud.com/oidc/endpoint/default":                      true,
		"https://adfs.contoso.com/adfs":                                               true,
		"https://sts.contoso.com/adfs/":                                               true,
		"https://contoso.okta.com":                                                    true,
		"https://contoso.okta.com/oauth2/default":                                     true,
		"https://dev-123.oktapreview.com/oauth2/default":                              true,
		"https://auth.pingone.eu/0f3a8e1c-1234-4c2b-9a5e-1b2c3d4e5f60/as":             true,
		"https://auth.pingone.com/0f3a8e1c-1234-4c2b-9a5e-1b2c3d4e5f60/as":            true,
		"https://contoso.verify.ibm.com/oidc/endpoint/default":                        true,
		"https://idcs-abc123.identity.oraclecloud.com":                                true,
		"https://contoso.accounts.ondemand.com":                                       true,
		"https://abc1234.id.cyberark.cloud/station/":                                  true,
		"https://abc1234.my.idaptive.app/station/":                                    true,
		"https://contoso.onelogin.com/oidc/2":                                         true,
		"https://sso-abc.sso.duosecurity.com/oidc/DIXXXXXXXXXXXXXXXXXX":               true,
		"https://CONTOSO.OKTA.COM.":                                                   true,
		"https://accounts.google.com":                                                 false,
		"https://keycloak.example.com/realms/main":                                    false,
		"https://auth.example.com/application/o/station/":                             false,
		"https://contoso.us.auth0.com/":                                               false,
		"https://gitlab.com":                                                          false,
		"https://zitadel.example.com":                                                 false,
		"https://okta.com.example.com":                                                false,
		"https://notokta.com":                                                         false,
		"https://example.com/realms/adfs-lookalike":                                   false,
		"http://127.0.0.1:5556/dex":                                                   false,
		"::not a url":                                                                 false,
	} {
		if got := EnterpriseIssuer(issuer); got != want {
			t.Errorf("EnterpriseIssuer(%q) = %v, want %v", issuer, got, want)
		}
	}
}
