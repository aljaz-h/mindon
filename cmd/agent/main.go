// Command mindon-agent reports a machine's metrics to a Mindon hub. It dials
// out to the hub, so nothing on this machine has to be exposed.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"github.com/aljaz-h/mindon/internal/agent"
	"github.com/aljaz-h/mindon/internal/version"
)

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func main() {
	insecureDefault, _ := strconv.ParseBool(os.Getenv("INSECURE"))
	noActionsDefault, _ := strconv.ParseBool(os.Getenv("DISABLE_ACTIONS"))
	noUpdateDefault, _ := strconv.ParseBool(os.Getenv("DISABLE_UPDATE"))
	diskHealthDefault, _ := strconv.ParseBool(os.Getenv("DISK_HEALTH"))
	hub := flag.String("hub", env("HUB_URL", ""), "hub URL, e.g. https://mindon.example.com (env HUB_URL)")
	token := flag.String("token", env("TOKEN", ""), "one-time enrollment token (env TOKEN)")
	keyFile := flag.String("key-file", env("KEY_FILE", "/var/lib/mindon-agent/key"), "where the agent key is stored (env KEY_FILE)")
	socket := flag.String("docker-socket", env("DOCKER_SOCKET", "/var/run/docker.sock"), "Docker or Podman socket (env DOCKER_SOCKET)")
	insecure := flag.Bool("insecure", insecureDefault, "allow a hub without HTTPS (env INSECURE)")
	noActions := flag.Bool("disable-actions", noActionsDefault, "refuse container actions and shells, even when the hub allows them (env DISABLE_ACTIONS)")
	noUpdate := flag.Bool("disable-update", noUpdateDefault, "refuse self-updates from the hub (env DISABLE_UPDATE)")
	diskHealth := flag.Bool("disk-health", diskHealthDefault, "read the disks' health data (SMART); needs access to the disks (env DISK_HEALTH)")
	logLevel := flag.String("log-level", env("LOG_LEVEL", "info"), "debug, info, warn or error")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println("mindon-agent", version.Version)
		return
	}
	var lvl slog.Level
	_ = lvl.UnmarshalText([]byte(*logLevel))
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lvl}))

	if *hub == "" {
		fmt.Fprintln(os.Stderr, "mindon-agent: set HUB_URL (or --hub); copy the command from \"Add server\" in Mindon")
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	col := agent.NewCollector(*socket, log)
	if *diskHealth {
		col.EnableDiskHealth()
	}
	if !col.HasDocker() {
		log.Info("no Docker socket found: reporting host metrics only", "socket", *socket)
	}
	c := &agent.Client{HubURL: *hub, Token: *token, KeyFile: *keyFile, Insecure: *insecure, DisableActions: *noActions, Collector: col, Log: log}
	if !*noUpdate {
		c.SelfUpdate = agent.NewSelfUpdate()
	}
	log.Info("mindon agent starting", "version", version.Version, "hub", *hub)
	if err := c.Run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "mindon-agent:", err)
		os.Exit(1)
	}
}
