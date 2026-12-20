package rosdockyml

// Integrations are the services whose labels rosdock reads (D-147): key integrations of the
// global file. On unless switched off; rosdock only reads labels and never asks a service.
type Integrations struct {
	Sablier   bool `json:"sablier"`
	DNSWeaver bool `json:"dnsweaver"`
}

// DefaultIntegrations apply without the key.
var DefaultIntegrations = Integrations{Sablier: true, DNSWeaver: true}

type integrationsYAML struct {
	Sablier   *bool `yaml:"sablier,omitempty"`
	DNSWeaver *bool `yaml:"dnsweaver,omitempty"`
}

// Integrations returns which integrations are on.
func (c *Config) Integrations() Integrations {
	out := DefaultIntegrations
	g, _ := c.files[GlobalPath].(*global)
	if g == nil || g.Integrations == nil {
		return out
	}
	if v := g.Integrations.Sablier; v != nil {
		out.Sablier = *v
	}
	if v := g.Integrations.DNSWeaver; v != nil {
		out.DNSWeaver = *v
	}
	return out
}

// IntegrationsFor returns which integrations are on for a host: its own setting where it has
// one, else the global one (D-158).
func (c *Config) IntegrationsFor(host string) Integrations {
	out := c.Integrations()
	o := c.HostIntegrations(host)
	if o.Sablier != nil {
		out.Sablier = *o.Sablier
	}
	if o.DNSWeaver != nil {
		out.DNSWeaver = *o.DNSWeaver
	}
	return out
}

// IntegrationOverrides are the switches of one host (D-158): nil follows the global switch,
// true and false set it for this host alone.
type IntegrationOverrides struct {
	Sablier   *bool `json:"sablier" yaml:"sablier,omitempty"`
	DNSWeaver *bool `json:"dnsweaver" yaml:"dnsweaver,omitempty"`
}

// HostIntegrations returns the switches of a host's own file; the zero value without one.
func (c *Config) HostIntegrations(host string) IntegrationOverrides {
	a, _ := c.files[host+"/"+FileName].(*agentFile)
	if a == nil || a.Integrations == nil {
		return IntegrationOverrides{}
	}
	return *a.Integrations
}

// SetHostIntegrations returns the file of a host with its switches set; with both following
// the global ones the key goes.
func SetHostIntegrations(data []byte, o IntegrationOverrides) ([]byte, error) {
	a, err := parseAgent(data)
	if err != nil {
		return nil, err
	}
	cur := IntegrationOverrides{}
	if a.Integrations != nil {
		cur = *a.Integrations
	}
	if same(cur.Sablier, o.Sablier) && same(cur.DNSWeaver, o.DNSWeaver) {
		return data, nil // no commit for what the file says already
	}
	none := o == (IntegrationOverrides{})
	return checkedAgent(setKey(data, "integrations", o, none))
}

// same reports whether two switches say the same: both unset, or both set alike.
func same(a, b *bool) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

// SetIntegrations returns the global file with integrations replaced: only what is off is
// written, and with everything on the key goes.
func SetIntegrations(data []byte, i Integrations) ([]byte, error) {
	if _, err := parseGlobal(data); err != nil {
		return nil, err
	}
	off := false
	var v integrationsYAML
	if !i.Sablier {
		v.Sablier = &off
	}
	if !i.DNSWeaver {
		v.DNSWeaver = &off
	}
	return checkedGlobal(setKey(data, "integrations", v, i == DefaultIntegrations))
}
