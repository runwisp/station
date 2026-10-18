package core

import "context"

// OrgProvisioner prepares storage for a new org before it goes active. It must
// be idempotent: a CreateOrg that failed part-way runs it again. Station's
// (pgdb.Provisioner) has nothing to do, since every org shares the org tables.
type OrgProvisioner interface {
	ProvisionOrg(ctx context.Context, orgID string) error
}

// OrgProvisioners runs each provisioner in order, stopping at the first error.
type OrgProvisioners []OrgProvisioner

// ProvisionOrg implements OrgProvisioner.
func (ps OrgProvisioners) ProvisionOrg(ctx context.Context, orgID string) error {
	for _, p := range ps {
		if err := p.ProvisionOrg(ctx, orgID); err != nil {
			return err
		}
	}
	return nil
}
