package oidc

import (
	"net/url"
	"strings"
)

// enterpriseDomains are the issuer hosts of the enterprise identity
// providers; a host matches one exactly or as a subdomain. Signing in through
// one of them needs a license key; every other provider is free. Checked
// against each vendor's docs and live discovery documents in November 2026.
// An enterprise provider on a custom domain (PingFederate, Okta or PingOne
// custom URL domains, ADFS without /adfs) isn't caught, and that is accepted.
var enterpriseDomains = []string{
	// Microsoft Entra ID: v2.0 issuers (global, US Gov, China) and v1 ones.
	"login.microsoftonline.com", "login.microsoftonline.us", "login.partner.microsoftonline.cn",
	"sts.windows.net", "sts.chinacloudapi.cn",
	// Okta, its preview, EMEA and US government cells.
	"okta.com", "oktapreview.com", "okta-emea.com", "okta-gov.com", "okta.mil",
	// Ping Identity Advanced Identity Cloud (ex ForgeRock Identity Cloud);
	// PingOne is matched by prefix in EnterpriseIssuer.
	"forgeblocks.com", "id.forgerock.io",
	// IBM Verify, and its older Cloud Identity tenants.
	"verify.ibm.com", "ice.ibmcloud.com",
	// Oracle Identity Cloud / OCI IAM identity domains: the default issuer
	// is the tenant-free https://identity.oraclecloud.com/.
	"identity.oraclecloud.com",
	// SAP Cloud Identity Services, including trial and China tenants.
	"accounts.ondemand.com", "accounts.cloud.sap", "accounts400.ondemand.com",
	"trial-accounts.ondemand.com", "accounts.sapcloud.cn",
	// CyberArk Identity (ex Idaptive).
	"id.cyberark.cloud", "my.idaptive.app",
	// OneLogin.
	"onelogin.com",
	// Cisco Duo SSO.
	"sso.duosecurity.com",
}

// microsoftConsumers is the tenant of personal Microsoft accounts. Its issuer
// sits on the Entra host, but it isn't an organization's directory.
const microsoftConsumers = "9188040d-6c67-4c5b-b112-36a304b66dad"

// EnterpriseIssuer reports whether issuer belongs to an enterprise identity
// provider: Microsoft Entra ID or ADFS, Okta, Ping Identity, IBM Security
// Verify, Oracle, SAP, CyberArk, OneLogin or Cisco Duo. Microsoft's B2C and
// External ID (customer sign-up tenants on b2clogin.com, ciamlogin.com) and
// personal Microsoft accounts don't count.
func EnterpriseIssuer(issuer string) bool {
	u, err := url.Parse(issuer)
	if err != nil {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	// ADFS, wherever it is hosted: its issuer is https://<host>/adfs.
	if first, _, _ := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/"); strings.EqualFold(first, "adfs") {
		return true
	}
	// PingOne: auth.pingone.<region TLD>.
	if strings.HasPrefix(host, "auth.pingone.") {
		return true
	}
	if strings.Contains(strings.ToLower(u.Path), microsoftConsumers) {
		return false
	}
	for _, d := range enterpriseDomains {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}
