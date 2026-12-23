package agent

import (
	"context"
	"errors"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
)

// payloadTimeout bounds the fetching of the files of a job: up to 32 MiB.
const payloadTimeout = 2 * time.Minute

// link is what the jobs of this host need from the server beyond their descriptor (package
// hostrun): the files of a deploy or check, and a place for the live log (architecture 5.9,
// 5.12). Both go over the connection of the agent, sealed and signed like every message.
type link struct{ r *runner }

// Payload fetches the files of job.
func (l link) Payload(ctx context.Context, job string) (protocol.Payload, error) {
	var pl protocol.Payload
	err := l.r.conn.exchangeAs(ctx, "/agent/v1/jobs/payload", protocol.TypeJobPayloadRequest, protocol.PayloadRequest{Job: job}, false,
		payloadTimeout, protocol.TypeJobPayload, protocol.MaxPayloadResponse, &pl)
	return pl, err
}

// Log delivers one part of the log of a job. A part that the server cannot take now is tried
// once more; after that it is lost, and the server notes the gap (the job goes on).
func (l link) Log(ctx context.Context, m protocol.JobLog) error {
	var err error
	for attempt := range 2 {
		var ok protocol.JobLogOK
		// Not compressed: the output of a container next to a secret too short to black out
		// would show in the length of a compressed message (as with CRIME).
		if err = l.r.conn.exchange(ctx, "/agent/v1/jobs/log", protocol.TypeJobLog, m, false, requestTimeout, &ok); err == nil {
			return nil
		}
		var re *RemoteError
		var rl *RateLimited
		wait := time.Second
		switch {
		case ctx.Err() != nil, errors.As(err, &re), errors.Is(err, ErrUnauthorized):
			return err // refused for good: the job is unknown, finished or the agent is not trusted
		case errors.As(err, &rl):
			wait = min(rl.RetryAfter, 10*time.Second)
		}
		if attempt == 0 && !l.r.sleep(ctx, wait) {
			return ctx.Err()
		}
	}
	return err
}
