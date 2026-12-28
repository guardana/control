package change

import "github.com/guardana/control/internal/mcpsetup/inventory"

// ShadowNow is whether the client reads the plan's server from somewhere else
// as its files stand now, whatever the plan says of it. It answers for a plan
// that was applied, of which no second plan can be made. env is as
// Request.LookupEnv, and nil is an environment that is not known.
func (p Plan) ShadowNow(env func(string) (string, bool)) (Shadow, error) {
	inv, err := p.discover(env)
	if err != nil {
		return Shadow{}, err
	}
	p.Inventory, p.Managed = inv, ManagedFile()
	return p.shadowOf(), nil
}

// discover is the inventory of the plan's project and home directory now, in
// which the path the operator gave still names the project, as it did in the
// plan's own.
func (p Plan) discover(env func(string) (string, bool)) (inventory.Inventory, error) {
	o := inventory.Options{Projects: []string{p.Project}, Home: p.Inventory.Home, LookupEnv: env}
	if p.Given != "" {
		o.Spelled = []string{p.Given}
	}
	return inventory.Discover(o)
}
