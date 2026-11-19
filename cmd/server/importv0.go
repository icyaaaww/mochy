package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"strings"

	"github.com/mochyai/mochy/internal/blob/s3"
	"github.com/mochyai/mochy/internal/host/app"
	hostdata "github.com/mochyai/mochy/internal/host/data"
	"github.com/mochyai/mochy/internal/host/domain"
	"github.com/mochyai/mochy/internal/host/wire"
	"github.com/mochyai/mochy/internal/identity/local"
	"github.com/mochyai/mochy/internal/kernel/wallclock"
	legacyapp "github.com/mochyai/mochy/internal/legacy/app"
	legacydata "github.com/mochyai/mochy/internal/legacy/data"
	legacydomain "github.com/mochyai/mochy/internal/legacy/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/pg"
)

// The old deployment's settings an import reads from the environment, so
// no password or key is in argv: the DSN of the old database (a copy will
// do), the DSN the old server was given when its key came from it, and
// its PROVIDER_ENCRYPTION_KEY.
const (
	V0DSNEnv = "MOCHY_V0_DSN"
	// V0DerivedFromEnv names the DSN the old server derived its key from;
	// unset, it is MOCHY_V0_DSN.
	V0DerivedFromEnv = V0DSNEnv + "_OF_KEY"
	V0SecretEnv      = "PROVIDER_ENCRYPTION_KEY"
)

// importV0 is `server import-v0 [import flags] [-- server flags]`: it
// copies the old system's database into the store the server flags name
// and writes the report. Exit 0 is a clean import, 3 one with problems
// (each in the report), 2 a configuration error, 1 a failure.
func importV0(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	own, server := args, []string(nil)
	for i, a := range args {
		if a == "--" {
			own, server = args[:i], args[i+1:]
			break
		}
	}
	set := flag.NewFlagSet("import-v0", flag.ContinueOnError)
	set.SetOutput(stderr)
	blobURL := set.String("v0-blob-url", "", "the old storage.blob_url (s3:// or file://); empty: the old deployment had none")
	reportPath := set.String("report", "", "write the report here as JSON; default stdout")
	newRoot := set.Bool("new-root-key", false, "accept a root key other than the old key (upstream sees new user hashes)")
	writeRoot := set.String("write-root-key", "", "only write the root key the import needs to this file (0600) and exit")
	if err := set.Parse(own); err != nil {
		return 2
	}
	keyDSN := getenv(V0DerivedFromEnv)
	if keyDSN == "" {
		keyDSN = getenv(V0DSNEnv)
	}
	oldKey, err := legacydomain.OldKey(getenv(V0SecretEnv), keyDSN)
	if err != nil {
		fmt.Fprintln(stderr, "import-v0:", err)
		return 2
	}
	if *writeRoot != "" {
		if err := os.WriteFile(*writeRoot, []byte(legacydomain.RootKey(oldKey)+"\n"), 0o600); err != nil {
			fmt.Fprintln(stderr, "import-v0:", err)
			return 1
		}
		return 0
	}
	if getenv(V0DSNEnv) == "" {
		fmt.Fprintln(stderr, "import-v0: "+V0DSNEnv+" is required")
		return 2
	}
	cfg, err := parseConfig(server, getenv, stderr)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	rep, code := runImport(ctx, cfg, getenv(V0DSNEnv), *blobURL, oldKey, *newRoot, stderr)
	if rep == nil {
		return code
	}
	out, err := json.MarshalIndent(rep, "", "  ")
	if err == nil {
		if *reportPath == "" {
			_, err = fmt.Fprintln(stdout, string(out))
		} else {
			err = os.WriteFile(*reportPath, append(out, '\n'), 0o600)
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, "import-v0: report:", err)
		return 1
	}
	return code
}

func runImport(ctx context.Context, cfg config, v0DSN, blobURL string, oldKey []byte, newRoot bool, stderr io.Writer) (*legacyapp.Report, int) {
	fail := func(code int, what string, err error) (*legacyapp.Report, int) {
		fmt.Fprintf(stderr, "import-v0: %s: %v\n", what, err)
		return nil, code
	}
	sd, err := hostdata.Open(cfg.StateDir)
	if err != nil {
		return fail(1, "state dir", err)
	}
	deploy, skills, err := loadDeploy(cfg.DeployConfig)
	if err != nil {
		return fail(2, "deploy config", err)
	}
	if cfg.SkillsDirs != "" {
		skills = cfg.SkillsDirs
	}
	memory, err := loadMemory(cfg.DeployConfig)
	if err != nil {
		return fail(2, "deploy config", err)
	}
	clk := wallclock.Clock{}
	cat := catalog(app.IdentityProvider{Provider: local.New()}, oidcProvider(cfg, clk, slog.Default()))
	asm := wire.New(cat, sd, sd, wire.Options{Version: version, Deploy: deploy, SkillsDirs: skills, Memory: memory})
	// An import runs no command: it plans without the sandbox the deploy
	// config's runner.enabled names, which this process does not link.
	cfg.Raw.Sandbox = ""
	plan, err := domain.Plan(domain.BinaryServer, cfg.Raw)
	if err == nil {
		err = cat.Check(plan)
	}
	if err != nil {
		return fail(2, "plan", err)
	}
	src, err := pg.OpenSource(ctx, v0DSN)
	if err != nil {
		return fail(1, "old database", err)
	}
	defer src.Close()
	v0, err := legacydata.Open(ctx, src)
	if err != nil {
		return fail(1, "old database", err)
	}
	blobs, err := v0Blobs(ctx, blobURL)
	if err != nil {
		return fail(2, "old blob store", err)
	}
	db, err := cat.Store[plan.Engine](nil)(ctx, plan.StoreDSN(), asm.Migrations())
	if err != nil {
		return fail(1, "store", err)
	}
	defer closeStore(db, stderr)
	id := legacydomain.Identity{SingleIssuer: local.Issuer, SingleSubject: local.Subject}
	if cfg.OIDC != nil {
		id.Issuer = cfg.OIDC.Issuer
	}
	rep, err := asm.Import(ctx, plan, db, wire.LegacyInput{Source: v0, Blobs: blobs, OldKey: oldKey, Identity: id, NewRootKey: newRoot})
	if err != nil {
		fmt.Fprintln(stderr, "import-v0: import:", err)
		return rep, 1
	}
	if !rep.Clean() {
		return rep, 3
	}
	return rep, 0
}

// closeStore retires the import's liveness row, so a server started next
// takes over at once, and closes the store.
func closeStore(db store.DB, stderr io.Writer) {
	if err := db.Process().Retire(context.Background()); err != nil {
		fmt.Fprintln(stderr, "import-v0: retire:", err)
	}
	if err := db.Close(); err != nil {
		fmt.Fprintln(stderr, "import-v0: close store:", err)
	}
}

// v0Blobs opens the old blob store read-only: s3:// through the S3
// provider (its prefix and endpoint parameters are the old URL's),
// file:// as the old file store's directory.
func v0Blobs(ctx context.Context, raw string) (legacyapp.V0Blobs, error) {
	if raw == "" {
		return legacydata.NoBlobs{}, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	switch u.Scheme {
	case "s3":
		s, err := s3.New(ctx, s3.Config{URL: raw})
		if err != nil {
			return nil, err
		}
		return legacydata.StoreBlobs{Store: s}, nil
	case "file":
		return legacydata.DirBlobs{Root: strings.TrimSuffix(u.Path, "/")}, nil
	}
	return nil, fmt.Errorf("scheme %q is neither s3 nor file", u.Scheme)
}
