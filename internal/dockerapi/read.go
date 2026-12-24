package dockerapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/events"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/volume"
	"github.com/moby/moby/client"
)

// The read calls of prompt 6.18. They return the types of the Docker API; package collect
// turns them into the objects of the protocol and hides values there.

// Containers lists every container, also stopped ones (GET /containers/json?all=1).
func (c *Client) Containers(ctx context.Context) ([]container.Summary, error) {
	r, err := c.api.ContainerList(ctx, client.ContainerListOptions{All: true})
	return r.Items, err
}

// Container inspects one container (GET /containers/{id}/json), without the costly sizes.
func (c *Client) Container(ctx context.Context, id string) (container.InspectResponse, error) {
	r, err := c.api.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	return r.Container, err
}

// Networks lists every network, also empty ones (GET /networks). Members come from the
// containers.
func (c *Client) Networks(ctx context.Context) ([]network.Summary, error) {
	r, err := c.api.NetworkList(ctx, client.NetworkListOptions{})
	return r.Items, err
}

// Volumes lists every volume (GET /volumes).
func (c *Client) Volumes(ctx context.Context) ([]volume.Volume, error) {
	r, err := c.api.VolumeList(ctx, client.VolumeListOptions{})
	return r.Items, err
}

// Images lists the images (GET /images/json), without intermediate layers.
func (c *Client) Images(ctx context.Context) ([]image.Summary, error) {
	r, err := c.api.ImageList(ctx, client.ImageListOptions{})
	return r.Items, err
}

// DiskUsage is what GET /system/df tells: totals per kind and the size of every volume.
type DiskUsage struct {
	Images, Containers, Volumes, BuildCache UsageTotal
	VolumeSizes                             map[string]int64 // volume name → bytes; -1 if Docker does not know
}

// UsageTotal is the disk usage of one kind of object.
type UsageTotal struct {
	Count, Active, SizeBytes, ReclaimableBytes int64
}

// DiskUsage reads GET /system/df. It is costly: the caller asks at most every
// ROSDOCK_CORE_DISK_USAGE_INTERVAL_SECONDS (prompt 6.18).
func (c *Client) DiskUsage(ctx context.Context) (DiskUsage, error) {
	r, err := c.api.DiskUsage(ctx, client.DiskUsageOptions{Containers: true, Images: true, Volumes: true, BuildCache: true, Verbose: true})
	if err != nil {
		return DiskUsage{}, err
	}
	out := DiskUsage{
		Images:      UsageTotal{r.Images.TotalCount, r.Images.ActiveCount, r.Images.TotalSize, r.Images.Reclaimable},
		Containers:  UsageTotal{r.Containers.TotalCount, r.Containers.ActiveCount, r.Containers.TotalSize, r.Containers.Reclaimable},
		Volumes:     UsageTotal{r.Volumes.TotalCount, r.Volumes.ActiveCount, r.Volumes.TotalSize, r.Volumes.Reclaimable},
		BuildCache:  UsageTotal{r.BuildCache.TotalCount, r.BuildCache.ActiveCount, r.BuildCache.TotalSize, r.BuildCache.Reclaimable},
		VolumeSizes: map[string]int64{},
	}
	for _, v := range r.Volumes.Items {
		size := int64(-1)
		if v.UsageData != nil {
			size = v.UsageData.Size
		}
		out.VolumeSizes[v.Name] = size
	}
	return out, nil
}

// maxStatsBytes bounds one answer of stats: a few KiB, more with many networks and disks.
const maxStatsBytes = 1 << 20

// Stats reads one sample of a container's counters (GET /containers/{id}/stats with
// stream=false and one-shot=true, prompt 6.22): at once, without the second sample Docker
// otherwise waits a second for. The caller computes rates from two of its own samples.
func (c *Client) Stats(ctx context.Context, id string) (container.StatsResponse, error) {
	var s container.StatsResponse
	// The zero options send stream=false and one-shot=true: the client sets one-shot when
	// neither Stream nor IncludePreviousSample is set.
	r, err := c.api.ContainerStats(ctx, id, client.ContainerStatsOptions{})
	if err != nil {
		return s, err
	}
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, maxStatsBytes+1))
	if err != nil {
		return s, err
	}
	if len(b) > maxStatsBytes {
		return s, fmt.Errorf("dockerapi: the stats of %s are larger than %d bytes", id, maxStatsBytes)
	}
	err = json.Unmarshal(b, &s)
	return s, err
}

// Events follows GET /events for containers, networks, volumes and images until ctx ends
// or the stream fails; the error channel then gets one error.
func (c *Client) Events(ctx context.Context) (<-chan events.Message, <-chan error) {
	f := client.Filters{}.Add("type", string(events.ContainerEventType), string(events.NetworkEventType),
		string(events.VolumeEventType), string(events.ImageEventType))
	r := c.api.Events(ctx, client.EventsListOptions{Filters: f})
	return r.Messages, r.Err
}

// Bounds of Logs: what it reads of one container. Watching looks at a few minutes of a log;
// a container that writes more than this in that time is cut, and says so.
const (
	maxLogBytes = 4 << 20
	maxLogLines = 20000
)

// LogLine is one line of the log of a container.
type LogLine struct {
	At     string // the timestamp Docker gives, RFC 3339 with nanoseconds
	Stderr bool
	Text   string
}

// Logs reads the log of a container written since a time (GET /containers/{id}/logs with
// timestamps, without follow), at most maxLogBytes and the last maxLogLines lines, in the
// order Docker wrote them. tty says the container has a terminal: then its log is one stream.
// cut reports that the log was longer than the bounds.
func (c *Client) Logs(ctx context.Context, id string, since time.Time, tty bool) (lines []LogLine, cut bool, err error) {
	r, err := c.api.ContainerLogs(ctx, id, client.ContainerLogsOptions{ShowStdout: true, ShowStderr: true, Timestamps: true,
		Since: strconv.FormatInt(since.Unix(), 10) + "." + fmt.Sprintf("%09d", since.Nanosecond()), Tail: strconv.Itoa(maxLogLines)})
	if err != nil {
		return nil, false, err
	}
	defer r.Close()
	body := &countingReader{r: io.LimitReader(r, maxLogBytes+1)}
	var out, errs bytes.Buffer
	if tty {
		_, err = io.Copy(&out, body)
	} else {
		_, err = stdcopy.StdCopy(&out, &errs, body)
	}
	cut = body.n > maxLogBytes
	if err != nil && !cut {
		return nil, false, err
	}
	lines = append(splitLog(out.Bytes(), false), splitLog(errs.Bytes(), true)...)
	slices.SortStableFunc(lines, func(a, b LogLine) int { return strings.Compare(a.At, b.At) })
	return lines, cut, nil
}

// countingReader counts what it reads.
type countingReader struct {
	r io.Reader
	n int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

// splitLog splits a log with timestamps into its lines. A line without a timestamp, such as
// one Docker split, takes that of the line before it, so that it keeps its place.
func splitLog(b []byte, stderr bool) []LogLine {
	var out []LogLine
	last := ""
	for line := range bytes.SplitSeq(b, []byte{'\n'}) {
		s := strings.TrimSuffix(string(line), "\r")
		if s == "" {
			continue
		}
		at, text, ok := strings.Cut(s, " ")
		if !ok || !strings.Contains(at, "T") {
			at, text = last, s
		}
		last = at
		out = append(out, LogLine{At: at, Stderr: stderr, Text: text})
	}
	return out
}
