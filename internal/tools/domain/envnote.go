package domain

import "fmt"

// CreatedEnv is the sandbox world a call's first operation made.
type CreatedEnv struct{ ID, WorkDir, Image string }

// Info is the world as the old formatEnvironmentInfo worded a container:
// the work dir, with the image when there is one.
func (c CreatedEnv) Info() string {
	if c.Image == "" {
		return c.WorkDir
	}
	return c.WorkDir + ", image: " + c.Image
}

// CreatedNote is the line the old file tools (Glob, Read, Write, Edit,
// Grep) appended to their result, newline first.
func CreatedNote(c CreatedEnv) string {
	return fmt.Sprintf("\nEnvironment auto-created: %s (workdir: %s)", c.ID, c.Info())
}

// CreatedExecNote is the note line exec_command put above its result,
// newline last.
func CreatedExecNote(c CreatedEnv) string {
	return fmt.Sprintf("Environment auto-created: %s (%s)\n", c.ID, c.Info())
}

// EnvironmentLabel keeps stored lifecycle values out of model-facing text.
func EnvironmentLabel(kind string) string {
	switch kind {
	case "persistent_workspace":
		return "workspace"
	case "ephemeral_sandbox":
		return "sandbox"
	}
	return kind
}
