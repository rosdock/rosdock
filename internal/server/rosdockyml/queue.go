package rosdockyml

import "fmt"

// The queue of deploys (prompt 6.10, D-175): in B2 only the limit of deploys that run at once on
// all hosts together. Policies, time windows, sites and waves come with B4.

// Limits of queue.max_parallel.
const (
	DefaultMaxParallel = 4
	MaxMaxParallel     = 64
)

type queueYAML struct {
	MaxParallel *int `yaml:"max_parallel"`
}

func (q *queueYAML) check() error {
	if q != nil && q.MaxParallel != nil && (*q.MaxParallel < 1 || *q.MaxParallel > MaxMaxParallel) {
		return fmt.Errorf("queue.max_parallel: 1 to %d", MaxMaxParallel)
	}
	return nil
}

// MaxParallel returns how many deploys may run at once, on all hosts together.
func (c *Config) MaxParallel() int {
	if g, _ := c.files[GlobalPath].(*global); g != nil && g.Queue != nil && g.Queue.MaxParallel != nil {
		return *g.Queue.MaxParallel
	}
	return DefaultMaxParallel
}
