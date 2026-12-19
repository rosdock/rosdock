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
