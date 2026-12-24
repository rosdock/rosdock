package findings

import (
	"strconv"

	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/thresholds"
)

// thresholdCodes are the codes of the thresholds of the metrics (6.22, D-174, step 6a).
var thresholdCodes = map[string]string{
	rosdockyml.ThresholdHostCPU:         CodeMetricsHostCPU,
	rosdockyml.ThresholdHostMemory:      CodeMetricsHostMemory,
	rosdockyml.ThresholdContainerMemory: CodeMetricsContainerMemory,
	rosdockyml.ThresholdDockerDisk:      CodeMetricsDockerDisk,
	rosdockyml.ThresholdDockerGrowth:    CodeMetricsDockerGrowth,
}

// thresholdRules reports what a host or its containers stay above. The values go into the
// findings without the value now, which changes with every delivery: the finding says the
// limit and for how long, the page of the host shows the values.
func (r *run) thresholdRules() {
	for _, o := range r.in.Over {
		code, ok := thresholdCodes[o.Name]
		if !ok {
			continue
		}
		level := Warning
		if o.Error {
			level = Error
		}
		kind, object := KindHost, r.in.Agent
		if o.Container != "" {
			kind, object = KindContainer, o.Container
		}
		kv := []string{"limit", o.Limit}
		if code != CodeMetricsDockerGrowth {
			kv = append(kv, "minutes", strconv.Itoa(o.Minutes))
		}
		r.add(level, code, kind, object, kv...)
	}
}

// Over is what thresholds.Of returns, for the input of the rules.
type Over = thresholds.Over
