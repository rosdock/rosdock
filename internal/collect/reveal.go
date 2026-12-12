package collect

import (
	"context"
	"slices"
	"strings"

	"github.com/moby/moby/api/types/container"

	"github.com/rosdock/rosdock/internal/dockerapi"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/redact"
)

// maxRevealBytes keeps the plaintext of one reveal well below the limit of job.result
// (1 MiB), with room for JSON escaping.
const maxRevealBytes = 384 << 10

// Reveal reads the container again and returns the plaintext of the value asked for, or of
// every value that rules hide (architecture 5.12, D-82). The container must have exactly the
// ID of the params: a name or a short ID is not enough. On failure it returns a result
// code of package protocol.
func Reveal(ctx context.Context, d Docker, rules *redact.Rules, p protocol.RevealParams) (protocol.RevealData, string) {
	in, err := d.Container(ctx, p.Container)
	if err != nil {
		if ctx.Err() == nil && dockerapi.IsNotFound(err) {
			return protocol.RevealData{}, protocol.ResultNoContainer
		}
		return protocol.RevealData{}, protocol.ResultDocker // no answer, or another error of Docker
	}
	if in.ID != p.Container || in.Config == nil {
		return protocol.RevealData{}, protocol.ResultNoContainer
	}
	var values []protocol.RevealedValue
	if p.All {
		values = hiddenValues(in.Config, rules)
	} else {
		v, ok := oneValue(in.Config, *p.Value)
		if !ok {
			return protocol.RevealData{}, protocol.ResultNoValue
		}
		values = []protocol.RevealedValue{v}
	}
	size := 0
	for i := range values {
		// Docker may hold any bytes; the result is JSON, which needs valid UTF-8.
		values[i].Name = strings.ToValidUTF8(values[i].Name, "\uFFFD")
		values[i].Value = strings.ToValidUTF8(values[i].Value, "\uFFFD")
		size += len(values[i].Name) + len(values[i].Value) + 32
	}
	if size > maxRevealBytes {
		return protocol.RevealData{}, protocol.ResultTooLarge
	}
	if values == nil {
		values = []protocol.RevealedValue{}
	}
	return protocol.RevealData{Values: values}, ""
}

// hiddenValues lists every value of c that rules hide, in the order of the UI: environment,
// labels, entrypoint, command, health check.
func hiddenValues(c *container.Config, rules *redact.Rules) []protocol.RevealedValue {
	var out []protocol.RevealedValue
	for _, e := range c.Env {
		name, value, ok := strings.Cut(e, "=")
		if ok && rules.Env(e) != e {
			out = append(out, protocol.RevealedValue{Kind: protocol.ValueEnv, Name: name, Value: value})
		}
	}
	keys := make([]string, 0, len(c.Labels))
	for k := range c.Labels {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if v := c.Labels[k]; rules.Label(k, v) != v {
			out = append(out, protocol.RevealedValue{Kind: protocol.ValueLabel, Name: k, Value: v})
		}
	}
	args := func(kind string, l []string) {
		hidden := rules.Args(l)
		for i := range l {
			if i < protocol.MaxListItems && hidden[i] != l[i] {
				out = append(out, protocol.RevealedValue{Kind: kind, Index: i, Value: l[i]})
			}
		}
	}
	args(protocol.ValueEntrypoint, c.Entrypoint)
	args(protocol.ValueCmd, c.Cmd)
	if c.Healthcheck != nil {
		args(protocol.ValueHealthcheck, c.Healthcheck.Test)
	}
	return out
}

// oneValue returns one value of c by its reference, hidden or not.
func oneValue(c *container.Config, ref protocol.ValueRef) (protocol.RevealedValue, bool) {
	out := protocol.RevealedValue{Kind: ref.Kind, Name: ref.Name, Index: ref.Index}
	pick := func(l []string) bool {
		if ref.Index >= len(l) {
			return false
		}
		out.Value = l[ref.Index]
		return true
	}
	switch ref.Kind {
	case protocol.ValueEnv:
		for _, e := range c.Env {
			if name, value, ok := strings.Cut(e, "="); ok && name == ref.Name {
				out.Value = value
				return out, true
			}
		}
		return out, false
	case protocol.ValueLabel:
		v, ok := c.Labels[ref.Name]
		out.Value = v
		return out, ok
	case protocol.ValueEntrypoint:
		return out, pick(c.Entrypoint)
	case protocol.ValueCmd:
		return out, pick(c.Cmd)
	case protocol.ValueHealthcheck:
		if c.Healthcheck == nil {
			return out, false
		}
		return out, pick(c.Healthcheck.Test)
	}
	return out, false
}
