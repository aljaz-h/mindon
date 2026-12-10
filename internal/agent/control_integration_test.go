package agent

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aljaz-h/mindon/internal/dockerapi"
	"github.com/aljaz-h/mindon/internal/protocol"
)

const testImage = "alpine:3.20"

// recorder collects the controller's replies.
type recorder struct {
	mu   sync.Mutex
	envs []protocol.Envelope
}

func (r *recorder) reply(e protocol.Envelope) {
	r.mu.Lock()
	r.envs = append(r.envs, e)
	r.mu.Unlock()
}

func (r *recorder) wait(t *testing.T, what string, ok func([]protocol.Envelope) bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		done := ok(r.envs)
		r.mu.Unlock()
		if done {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func logText(envs []protocol.Envelope, sub string) (string, bool) {
	var b strings.Builder
	ended := false
	for _, e := range envs {
		if e.Type != protocol.TypeLogsChunk {
			continue
		}
		var c protocol.LogsChunk
		_ = e.Decode(&c)
		if c.Sub != sub {
			continue
		}
		for _, l := range c.Lines {
			fmt.Fprintf(&b, "%s|%s\n", l.Stream, l.Msg)
		}
		ended = ended || c.End
	}
	return b.String(), ended
}

func env(t *testing.T, typ string, payload any) protocol.Envelope {
	e, err := protocol.New(typ, payload)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func dockerOrSkip(t *testing.T) *dockerapi.Client {
	t.Helper()
	if !dockerapi.SocketAvailable(dockerapi.DefaultSocket) {
		t.Skip("no Docker socket")
	}
	d := dockerapi.New(dockerapi.DefaultSocket)
	ctx := context.Background()
	if _, err := d.Info(ctx); err != nil {
		t.Skipf("docker not reachable: %v", err)
	}
	if id, _ := d.ImageID(ctx, testImage); id == "" {
		t.Skipf("image %s not present", testImage)
	}
	return d
}

func runContainer(t *testing.T, d *dockerapi.Client, name, image string, tty bool, script string) string {
	t.Helper()
	ctx := context.Background()
	_ = d.Remove(ctx, name, true)
	id, err := d.Create(ctx, name, map[string]any{"Image": image, "Tty": tty, "Cmd": []string{"sh", "-c", script}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Remove(context.Background(), name, true) })
	if err := d.Start(ctx, id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestControllerLogsActionsExec(t *testing.T) {
	d := dockerOrSkip(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	id := runContainer(t, d, "mindon-test-logs", testImage, false,
		`trap 'exit 0' TERM; echo hello; printf '\033[31mred\033[0m\n'; echo oops >&2; i=0; while true; do i=$((i+1)); echo tick $i; sleep 0.1; done`)

	ctrl := NewController(d, log, true)
	defer ctrl.StopAll()
	rec := &recorder{}

	// Logs: tail then follow, stdout and stderr apart, colours stripped.
	ctrl.Handle(ctx, env(t, protocol.TypeLogsSubscribe, protocol.LogsSubscribe{Sub: "s1", DockerID: id, Tail: 100, Follow: true}), rec.reply)
	rec.wait(t, "followed lines", func(es []protocol.Envelope) bool {
		txt, _ := logText(es, "s1")
		return strings.Contains(txt, "out|hello") && strings.Contains(txt, "err|oops") && strings.Contains(txt, "out|red\n") && strings.Contains(txt, "tick 5")
	})
	ctrl.Handle(ctx, env(t, protocol.TypeLogsUnsubscribe, protocol.LogsUnsubscribe{Sub: "s1"}), rec.reply)

	// Since: only lines after a point in time.
	since := time.Now().UnixMilli()
	time.Sleep(300 * time.Millisecond)
	ctrl.Handle(ctx, env(t, protocol.TypeLogsSubscribe, protocol.LogsSubscribe{Sub: "s2", DockerID: id, Since: since, Follow: false}), rec.reply)
	rec.wait(t, "since stream to end", func(es []protocol.Envelope) bool {
		txt, ended := logText(es, "s2")
		return ended && strings.Contains(txt, "tick") && !strings.Contains(txt, "hello")
	})

	// Actions.
	run := func(action string) protocol.ActionResult {
		t.Helper()
		return ctrl.runAction(ctx, protocol.ActionRun{ID: action, Action: action, DockerID: id})
	}
	if r := run(protocol.ActionRestart); !r.OK {
		t.Fatalf("restart: %+v", r)
	}
	if r := run(protocol.ActionStop); !r.OK {
		t.Fatalf("stop: %+v", r)
	}
	if insp, _ := d.Inspect(ctx, id); insp.State.Status != "exited" {
		t.Fatalf("after stop: %s", insp.State.Status)
	}
	if r := run(protocol.ActionStart); !r.OK {
		t.Fatalf("start: %+v", r)
	}
	if r := NewController(d, log, false).runAction(ctx, protocol.ActionRun{Action: protocol.ActionStop, DockerID: id}); r.OK || !strings.Contains(r.Error, "turned off") {
		t.Fatalf("actions should be refused when disabled: %+v", r)
	}

	// Shell.
	ctrl.Handle(ctx, env(t, protocol.TypeExecStart, protocol.ExecStart{Session: "x1", DockerID: id, Cols: 80, Rows: 24}), rec.reply)
	time.Sleep(300 * time.Millisecond)
	ctrl.Handle(ctx, env(t, protocol.TypeExecInput, protocol.ExecData{Session: "x1", Data: []byte("echo hi-$((40+2))\n")}), rec.reply)
	rec.wait(t, "shell output", func(es []protocol.Envelope) bool { return strings.Contains(execOut(es, "x1"), "hi-42") })
	ctrl.Handle(ctx, env(t, protocol.TypeExecInput, protocol.ExecData{Session: "x1", Data: []byte("exit 3\n")}), rec.reply)
	rec.wait(t, "shell exit", func(es []protocol.Envelope) bool {
		for _, e := range es {
			if e.Type == protocol.TypeExecExit {
				var x protocol.ExecExit
				_ = e.Decode(&x)
				return x.Code == 3
			}
		}
		return false
	})

	// Remove.
	if r := run(protocol.ActionRemove); !r.OK {
		t.Fatalf("remove: %+v", r)
	}
	if _, err := d.Inspect(ctx, id); !dockerapi.IsNotFound(err) {
		t.Fatalf("container should be gone: %v", err)
	}
}

func execOut(es []protocol.Envelope, session string) string {
	var b strings.Builder
	for _, e := range es {
		if e.Type == protocol.TypeExecOutput {
			var x protocol.ExecData
			_ = e.Decode(&x)
			if x.Session == session {
				b.Write(x.Data)
			}
		}
	}
	return b.String()
}

func TestControllerTTYLogs(t *testing.T) {
	d := dockerOrSkip(t)
	ctx := context.Background()
	id := runContainer(t, d, "mindon-test-tty", testImage, true, `echo one; echo two; sleep 30`)
	ctrl := NewController(d, slog.New(slog.NewTextHandler(io.Discard, nil)), true)
	defer ctrl.StopAll()
	rec := &recorder{}
	ctrl.Handle(ctx, env(t, protocol.TypeLogsSubscribe, protocol.LogsSubscribe{Sub: "t", DockerID: id, Tail: 10, Follow: false}), rec.reply)
	rec.wait(t, "tty lines", func(es []protocol.Envelope) bool {
		txt, ended := logText(es, "t")
		return ended && txt == "out|one\nout|two\n"
	})
}

func TestRecreateWithNewImage(t *testing.T) {
	d := dockerOrSkip(t)
	ctx := context.Background()
	// A local tag first points at the test image, then moves to a newer
	// image (committed from a container, so no registry is needed), like a
	// pull of a new release would.
	builder := runContainer(t, d, "mindon-test-builder", testImage, false, `echo v2 > /version`)
	time.Sleep(300 * time.Millisecond)
	newer := "mindon-test-app:v2"
	if err := d.Commit(ctx, builder, "mindon-test-app", "v2"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.RemoveImage(context.Background(), newer) })
	if err := d.Tag(ctx, testImage, "mindon-test-app", "stable"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.RemoveImage(context.Background(), "mindon-test-app:stable") })
	id := runContainer(t, d, "mindon-test-recreate", "mindon-test-app:stable", false, `trap 'exit 0' TERM; while true; do sleep 1; done`)
	t.Cleanup(func() { _ = d.Remove(context.Background(), "mindon-test-recreate-mindon-old", true) })

	ctrl := NewController(d, slog.New(slog.NewTextHandler(io.Discard, nil)), true)
	raw, err := d.InspectRaw(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, msg, err := ctrl.recreate(ctx, id, raw); err != nil || !strings.Contains(msg, "up to date") {
		t.Fatalf("same image should be a no-op: %q %v", msg, err)
	}
	if err := d.Tag(ctx, "mindon-test-app:v2", "mindon-test-app", "stable"); err != nil {
		t.Fatal(err)
	}
	newID, msg, err := ctrl.recreate(ctx, id, raw)
	if err != nil {
		t.Fatalf("recreate: %v", err)
	}
	t.Logf("%s", msg)
	insp, err := d.Inspect(ctx, "mindon-test-recreate")
	if err != nil || insp.ID != newID || insp.State.Status != "running" {
		t.Fatalf("new container: %+v %v", insp, err)
	}
	want, _ := d.ImageID(ctx, newer)
	if insp.Image != want {
		t.Fatalf("new container runs %s, want %s", insp.Image, want)
	}
	if _, err := d.Inspect(ctx, id); !dockerapi.IsNotFound(err) {
		t.Fatalf("old container should be removed: %v", err)
	}
}
