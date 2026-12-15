package routes

// staticTraefik returns the entry points of Traefik's static configuration file from the
// repository (D-116); built in the next step.
func (h *host) staticTraefik(p *proxyState, a traefikArgs) map[string]int { return nil }

// dynamicTraefik returns the configuration of Traefik's dynamic files from the repository
// (D-63, D-116); built in the next step.
func (h *host) dynamicTraefik(p *proxyState, a traefikArgs) *traefikConf { return nil }
