package imageupd

import (
	"context"
	"slices"
	"time"
)

// Registry is what Check asks; *Client implements it.
type Registry interface {
	Digest(ctx context.Context, ref Ref) (string, error)
	Tags(ctx context.Context, ref Ref) ([]string, error)
	Created(ctx context.Context, ref Ref, digest string, p Platform) (time.Time, error)
}

// Check asks the registry about one reference and returns the new result, starting from
// the previous one: a digest or a higher tag keeps the time it first appeared, and an error
// keeps the last digest, so that a short outage does not hide a known update. platform, if
// set (updates.platform), is used for the build date of a base instead of the hosts' own.
// The returned error is that of the check, for the log; it is also in Result.Error.
func Check(ctx context.Context, reg Registry, ref Ref, w *Want, prev Result, now time.Time, platform string) (Result, error) {
	r := prev
	r.Ref, r.Checked, r.Error = ref.String(), now, ""
	r.Seen = make([]string, 0, len(w.Digests))
	for d := range w.Digests {
		r.Seen = append(r.Seen, d)
	}
	slices.Sort(r.Seen)

	digest, err := reg.Digest(ctx, ref)
	newer, newerKnown := "", false
	if err == nil {
		if w.Created && (prev.CreatedFor != digest || prev.Created.IsZero()) {
			created, cerr := baseCreated(ctx, reg, ref, digest, w, platform)
			if cerr != nil {
				r.CreatedError = ErrorCode(cerr)
			} else {
				r.Created, r.CreatedFor, r.CreatedError = created, digest, ""
			}
		}
		if w.TagSearch {
			newer, err = higherTag(ctx, reg, ref, w.Pattern)
			newerKnown = err == nil
		}
	}
	if digest != "" && digest != r.Digest {
		r.Digest, r.DigestSince = digest, now
	}
	if !w.TagSearch {
		newer, newerKnown = "", true // no search (rosdock.update: digest, or no version tag)
	}
	if newerKnown && newer != r.Newer {
		r.Newer, r.NewerSince = newer, time.Time{}
		if newer != "" {
			r.NewerSince = now
		}
	}
	if err != nil {
		r.Error = ErrorCode(err)
	}
	return r, err
}

// higherTag looks for a higher tag: with the pattern of rosdock.update.tags as it is given,
// else without pre-release lines.
func higherTag(ctx context.Context, reg Registry, ref Ref, pattern string) (string, error) {
	if pattern != "" {
		if _, ok := CompilePattern(pattern); !ok {
			return "", &Error{Code: ErrPattern}
		}
	}
	tags, err := reg.Tags(ctx, ref)
	if err != nil {
		return "", err
	}
	if pattern != "" {
		return NewerTag(ref.Tag, tags, pattern), nil
	}
	return StableNewer(ctx, func(ctx context.Context, tag string) (string, error) {
		return reg.Digest(ctx, ref.WithTag(tag))
	}, ref.Tag, tags)
}

// baseCreated is the build date of a base for the platform of the hosts that build on it
// (or the one set). If they run on different platforms, the first that the base offers
// counts: the date differs little between platforms.
func baseCreated(ctx context.Context, reg Registry, ref Ref, digest string, w *Want, platform string) (time.Time, error) {
	var plats []Platform
	if p, ok := ParsePlatform(platform); ok {
		plats = []Platform{p}
	} else {
		keys := make([]string, 0, len(w.Platforms))
		for k := range w.Platforms {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			plats = append(plats, w.Platforms[k])
		}
		if len(plats) == 0 {
			plats = []Platform{HostPlatform("")}
		}
	}
	var err error
	for _, p := range plats {
		var t time.Time
		if t, err = reg.Created(ctx, ref, digest, p); err == nil || ErrorCode(err) != ErrNoPlatform {
			return t, err
		}
	}
	return time.Time{}, err
}
