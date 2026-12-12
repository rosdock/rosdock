package dockerapi

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/events"

	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
)

// The real client reads the real answers of Docker 29.10 in an LXC (prompt 6.24): with
// lxcfs the daemon tells the limits of the LXC, not those of the machine.
func TestLXCRecording(t *testing.T) {
	d := dockertest.LXC(t)
	c, err := New("unix://" + d.Socket)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx := context.Background()
	if err := c.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	h, err := c.Host(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if h.CPUs != 1 || h.MemoryBytes != 1<<30 || h.StorageDriver != "overlayfs" || h.DockerVersion != "29.10.2" ||
		h.APIVersion != "1.57" || h.Name != "lxc-sample" || h.OSType != "linux" || h.Architecture != "x86_64" {
		t.Fatalf("host: %+v", h)
	}
	list, err := c.Containers(ctx)
	if err != nil || len(list) != 3 {
		t.Fatalf("containers: %d %v", len(list), err)
	}
	web, err := c.Container(ctx, d.ID("rosdock-sample-web-1"))
	if err != nil || web.State.Health == nil || web.State.Health.Status != "healthy" || web.HostConfig.Memory != 128<<20 {
		t.Fatalf("inspect: %v", err)
	}
	if _, err := c.Container(ctx, strings.Repeat("0", 64)); err == nil {
		t.Fatal("inspect of a container that does not exist")
	}
	nets, err := c.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, n := range nets {
		names = append(names, n.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"bridge", "host", "none", "rosdock-sample_back", "rosdock-sample_front"}) {
		t.Fatalf("networks: %v", names)
	}
	vols, err := c.Volumes(ctx)
	if err != nil || len(vols) != 2 {
		t.Fatalf("volumes: %d %v", len(vols), err)
	}
	imgs, err := c.Images(ctx)
	if err != nil || len(imgs) != 2 {
		t.Fatalf("images: %d %v", len(imgs), err)
	}
	du, err := c.DiskUsage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if du.VolumeSizes["rosdock-sample_data"] != 1393 || du.VolumeSizes["rosdock-sample-orphan"] != 0 ||
		du.Images.Count != 2 || du.Containers.Count != 3 || du.Volumes.Count != 2 || du.Images.SizeBytes <= 0 {
		t.Fatalf("disk usage: %+v", du)
	}
	ectx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	msgs, errs := c.Events(ectx)
	var got []events.Message
	for len(got) < 23 {
		select {
		case m := <-msgs:
			got = append(got, m)
		case err := <-errs:
			t.Fatalf("events after %d: %v", len(got), err)
		}
	}
	if got[0].Type != events.ImageEventType || got[0].Action != "pull" {
		t.Fatalf("first event: %+v", got[0])
	}
}
