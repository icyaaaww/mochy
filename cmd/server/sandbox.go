package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/execenv/docker"
	"github.com/mochyai/mochy/internal/host/domain"
)

// sandboxSetting picks the sandbox: --sandbox=docker, MOCHY_SANDBOX, or the
// old runner.enabled (RUNNER_ENABLED=true); "none" or empty runs none.
const sandboxSetting = "sandbox"

// sandboxConfig is the Docker sandbox's settings from the old runner block
// (and its env overrides, which applyOldSections and here apply); a zero
// field takes the old runner's default.
func sandboxConfig(f *deployFile, getenv func(string) string) docker.Config {
	var c docker.Config
	if f != nil {
		r := f.Runner
		c = docker.Config{LabelPrefix: r.LabelPrefix, Image: r.DefaultImage, MemoryBytes: r.MemoryLimit,
			NanoCPUs: r.NanoCPUs, NetworkMode: r.NetworkMode, WorkDir: r.WorkDir}
		if r.TaskTimeout > 0 {
			c.TaskTimeout = time.Duration(r.TaskTimeout) * time.Second
		}
	}
	if v := getenv("RUNNER_DEFAULT_IMAGE"); v != "" {
		c.Image = v
	}
	if v := getenv("RUNNER_WORK_DIR"); v != "" {
		c.WorkDir = v
	}
	c.Provider = string(domain.SandboxDocker)
	return c
}

// planSandbox is the sandbox the flag names, or with none given the old
// runner.enabled.
func planSandbox(flagValue string, f *deployFile) (domain.SandboxProviderID, error) {
	switch flagValue {
	case "":
		if f != nil && f.Runner.Enabled {
			return domain.SandboxDocker, nil
		}
		return "", nil
	case "none":
		return "", nil
	case string(domain.SandboxDocker):
		return domain.SandboxDocker, nil
	}
	return "", fmt.Errorf("%w: sandbox %q (docker or none)", domain.ErrInvalidConfig, flagValue)
}

// dockerSandbox builds the Docker provider. A daemon that does not answer
// now is logged and the server starts: every operation on a world is
// unavailable until it answers, as the old server ran on without Docker.
func dockerSandbox(c docker.Config, log *slog.Logger) func(domain.RawConfig) (execenv.Provisioner, error) {
	return func(domain.RawConfig) (execenv.Provisioner, error) {
		p, err := docker.New(c, log)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := p.Ping(ctx); err != nil {
			log.Warn("server: the Docker daemon does not answer; sandbox operations fail until it does", "err", err)
		}
		return p, nil
	}
}
