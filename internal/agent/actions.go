package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"strings"
	"time"

	"github.com/aljaz-h/mindon/internal/protocol"
)

const stopTimeout = 30 * time.Second

func (c *Controller) runAction(ctx context.Context, req protocol.ActionRun) protocol.ActionResult {
	res := protocol.ActionResult{ID: req.ID}
	fail := func(err error) protocol.ActionResult {
		res.Error = err.Error()
		return res
	}
	if req.Action == protocol.ActionInspect && c.docker != nil {
		raw, err := c.docker.InspectRaw(ctx, req.DockerID)
		if err != nil {
			return fail(err)
		}
		out, err := redactInspect(raw)
		if err != nil {
			return fail(err)
		}
		res.OK, res.Message = true, string(out)
		return res
	}
	switch {
	case c.docker == nil:
		return fail(errors.New("no Docker socket on this host"))
	case !c.allowActions:
		return fail(errors.New("container actions are turned off on this agent (DISABLE_ACTIONS)"))
	case req.Action != protocol.ActionStart && c.isSelf(req.DockerID):
		return fail(errors.New("Mindon can't stop, restart or remove the container it runs in"))
	}
	var err error
	switch req.Action {
	case protocol.ActionStart:
		err = c.docker.Start(ctx, req.DockerID)
		res.Message = "Started"
	case protocol.ActionStop:
		err = c.docker.Stop(ctx, req.DockerID, stopTimeout)
		res.Message = "Stopped"
	case protocol.ActionRestart:
		err = c.docker.Restart(ctx, req.DockerID, stopTimeout)
		res.Message = "Restarted"
	case protocol.ActionRemove:
		err = c.docker.Remove(ctx, req.DockerID, true)
		res.Message = "Removed"
	case protocol.ActionPullRecreate:
		res.NewDockerID, res.Message, err = c.pullRecreate(ctx, req.DockerID)
	default:
		err = fmt.Errorf("unknown action %q", req.Action)
	}
	if err != nil {
		return fail(err)
	}
	res.OK = true
	return res
}

// pullRecreate pulls the container's image and, if it changed, replaces the
// container with an identical one using the new image. On failure the old
// container is put back the way it was.
func (c *Controller) pullRecreate(ctx context.Context, id string) (string, string, error) {
	raw, err := c.docker.InspectRaw(ctx, id)
	if err != nil {
		return "", "", err
	}
	cfg, _ := raw["Config"].(map[string]any)
	host, _ := raw["HostConfig"].(map[string]any)
	ref, _ := cfg["Image"].(string)
	name := strings.TrimPrefix(str(raw["Name"]), "/")
	if cfg == nil || host == nil || ref == "" || name == "" {
		return "", "", errors.New("could not read the container's configuration")
	}
	if strings.HasPrefix(ref, "sha256:") {
		return "", "", errors.New("the container was created from an image id, not a name, so there is nothing to pull")
	}
	if err := c.docker.Pull(ctx, ref); err != nil {
		return "", "", err
	}
	return c.recreate(ctx, id, raw)
}

// recreate replaces the container if its image reference now points to a
// different image than the one it runs.
func (c *Controller) recreate(ctx context.Context, id string, raw map[string]any) (string, string, error) {
	cfg, _ := raw["Config"].(map[string]any)
	host, _ := raw["HostConfig"].(map[string]any)
	ref, _ := cfg["Image"].(string)
	oldImage, _ := raw["Image"].(string)
	name := strings.TrimPrefix(str(raw["Name"]), "/")
	fullID := str(raw["Id"])
	newImage, err := c.docker.ImageID(ctx, ref)
	if err != nil {
		return "", "", err
	}
	if newImage == oldImage {
		return id, "Already up to date (" + ref + ")", nil
	}

	state, _ := raw["State"].(map[string]any)
	running, _ := state["Running"].(bool)
	body := maps.Clone(cfg)
	if h, _ := body["Hostname"].(string); h != "" && strings.HasPrefix(fullID, h) {
		delete(body, "Hostname") // the default hostname is the old container's id
	}
	body["HostConfig"] = host
	first, rest := splitNetworks(raw, str(host["NetworkMode"]))
	if first != "" {
		body["NetworkingConfig"] = map[string]any{"EndpointsConfig": map[string]any{first: rest[first]}}
	}

	if running {
		if err := c.docker.Stop(ctx, id, stopTimeout); err != nil {
			return "", "", fmt.Errorf("stop old container: %w", err)
		}
	}
	backup := name + "-mindon-old"
	if err := c.docker.Rename(ctx, id, backup); err != nil {
		c.restore(ctx, id, name, running, "")
		return "", "", fmt.Errorf("rename old container: %w", err)
	}
	newID, err := c.docker.Create(ctx, name, body)
	if err != nil {
		c.restore(ctx, id, name, running, "")
		return "", "", fmt.Errorf("create new container: %w", err)
	}
	for net, ep := range rest {
		if net == first {
			continue
		}
		if err := c.docker.NetworkConnect(ctx, net, newID, ep); err != nil {
			c.restore(ctx, id, name, running, newID)
			return "", "", fmt.Errorf("connect network %s: %w", net, err)
		}
	}
	if running {
		if err := c.docker.Start(ctx, newID); err != nil {
			c.restore(ctx, id, name, running, newID)
			return "", "", fmt.Errorf("start new container: %w", err)
		}
	}
	if err := c.docker.Remove(ctx, id, true); err != nil {
		c.log.Warn("could not remove the replaced container", "id", id, "err", err)
	}
	return newID, "Recreated with the new " + ref, nil
}

// restore undoes a failed recreate: drop the new container, give the old one
// its name back and start it again.
func (c *Controller) restore(ctx context.Context, oldID, name string, running bool, newID string) {
	ctx = context.WithoutCancel(ctx)
	if newID != "" {
		_ = c.docker.Remove(ctx, newID, true)
	}
	_ = c.docker.Rename(ctx, oldID, name)
	if running {
		_ = c.docker.Start(ctx, oldID)
	}
}

// splitNetworks returns the network to create the container on and the
// endpoint settings of every network, without the fields Docker assigns.
func splitNetworks(raw map[string]any, mode string) (string, map[string]any) {
	ns, _ := raw["NetworkSettings"].(map[string]any)
	nets, _ := ns["Networks"].(map[string]any)
	out := map[string]any{}
	for name, v := range nets {
		ep, _ := v.(map[string]any)
		clean := map[string]any{}
		for _, k := range []string{"IPAMConfig", "Links", "DriverOpts"} {
			if ep[k] != nil {
				clean[k] = ep[k]
			}
		}
		if aliases, ok := ep["Aliases"].([]any); ok {
			keep := []any{}
			id := str(raw["Id"])
			for _, a := range aliases {
				if s := str(a); s != "" && !strings.HasPrefix(id, s) {
					keep = append(keep, s)
				}
			}
			clean["Aliases"] = keep
		}
		out[name] = clean
	}
	if _, ok := out[mode]; ok {
		return mode, out
	}
	for name := range out {
		if mode == "default" && name == "bridge" {
			return name, out
		}
	}
	return "", out
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

var secretEnv = regexp.MustCompile(`(?i)(pass|secret|token|key|credential|auth|private|cookie|session|dsn|salt)`)

// redactInspect masks the values of environment variables whose names look
// like secrets, so `docker inspect` can be shown without leaking them.
func redactInspect(v map[string]any) ([]byte, error) {
	if cfg, ok := v["Config"].(map[string]any); ok {
		if env, ok := cfg["Env"].([]any); ok {
			for i, e := range env {
				s, _ := e.(string)
				if name, _, found := strings.Cut(s, "="); found && secretEnv.MatchString(name) {
					env[i] = name + "=••••••"
				}
			}
		}
	}
	return json.MarshalIndent(v, "", "  ")
}
