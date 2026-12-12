// Package dockerapi is rosdock's access to the Docker API (prompt 5.5, architecture 8.4,
// threat model M-DOCKER-01).
//
// It uses the official client, but only over a local Unix socket, and every request is
// checked against an allowlist before it is sent. The client itself stays inside this
// package: other packages get only the methods defined here. The official client opens
// upgraded connections (attach, exec start) with its own dialer, outside the allowlist;
// this package therefore offers no such method until one is added with its own check.
package dockerapi

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/client"

	"github.com/rosdock/rosdock/internal/netx"
)

// Client talks to one Docker daemon.
type Client struct {
	api *client.Client
}

// New connects to the Docker socket given as unix:///path. Nothing is sent yet.
func New(socketURL string) (*Client, error) {
	u, err := url.Parse(socketURL)
	if err != nil || u.Scheme != "unix" || u.Host != "" || !path.IsAbs(u.Path) {
		return nil, errors.New("dockerapi: only unix:///path sockets are supported")
	}
	hc, err := netx.NewUnixClient(u.Path, allow)
	if err != nil {
		return nil, err
	}
	// WithHost first: it configures the default transport, which WithHTTPClient then
	// replaces with the checked one. No option reads DOCKER_HOST or DOCKER_API_VERSION.
	api, err := client.New(
		client.WithHost(socketURL),
		client.WithHTTPClient(hc),
		client.WithUserAgent("rosdock"),
	)
	if err != nil {
		return nil, fmt.Errorf("dockerapi: %w", err)
	}
	return &Client{api: api}, nil
}

// ErrNotFound is what Docker answers for an object that does not exist; fakes in tests
// return it too.
var ErrNotFound = cerrdefs.ErrNotFound

// IsNotFound reports whether err says that the object does not exist, as opposed to a
// Docker that does not answer.
func IsNotFound(err error) bool {
	return cerrdefs.IsNotFound(err)
}

// Close releases idle connections.
func (c *Client) Close() error {
	return c.api.Close()
}

// Ping checks that the daemon answers and agrees on an API version.
func (c *Client) Ping(ctx context.Context) error {
	_, err := c.api.Ping(ctx, client.PingOptions{NegotiateAPIVersion: true})
	return err
}

// HostInfo is what the daemon tells about its host (GET /info and GET /version).
type HostInfo struct {
	Name            string
	OperatingSystem string
	OSType          string
	KernelVersion   string
	Architecture    string
	CPUs            int
	MemoryBytes     int64
	DockerVersion   string
	APIVersion      string
	SystemTime      string
	StorageDriver   string
}

// Host reads info and version of the daemon.
func (c *Client) Host(ctx context.Context) (HostInfo, error) {
	info, err := c.api.Info(ctx, client.InfoOptions{})
	if err != nil {
		return HostInfo{}, err
	}
	v, err := c.api.ServerVersion(ctx, client.ServerVersionOptions{})
	if err != nil {
		return HostInfo{}, err
	}
	i := info.Info
	return HostInfo{
		Name: i.Name, OperatingSystem: i.OperatingSystem, OSType: i.OSType, KernelVersion: i.KernelVersion,
		Architecture: i.Architecture, CPUs: i.NCPU, MemoryBytes: i.MemTotal, DockerVersion: i.ServerVersion,
		APIVersion: v.APIVersion, SystemTime: i.SystemTime, StorageDriver: i.Driver,
	}, nil
}
