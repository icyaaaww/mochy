package launch

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"strings"
	"time"
)

// AdminDSN is the dedicated tmpfs test server.
const AdminDSN = "postgres://test:test@127.0.0.1:55460/mochy?sslmode=disable"

// PGContainer runs that server; psql runs inside it, so this module needs
// no PostgreSQL driver.
const PGContainer = "mochy-test-pg"

// ErrSharedServer refuses the shared development server.
var ErrSharedServer = errors.New("launch: refusing the shared PostgreSQL on port 55449")

// DB is one run's database on the test server.
type DB struct {
	DSN       string // what the servers connect with
	Name      string
	admin     *url.URL
	container string
}

// CreateDB creates mochy_e2e_<random> on the server admin names.
func CreateDB(ctx context.Context, admin, container string) (*DB, error) {
	u, err := url.Parse(admin)
	if err != nil || u.Host == "" || u.User == nil {
		return nil, fmt.Errorf("launch: bad admin DSN %q", admin)
	}
	if u.Port() == "55449" {
		return nil, ErrSharedServer
	}
	var r [4]byte
	_, _ = rand.Read(r[:])
	db := &DB{Name: "mochy_e2e_" + hex.EncodeToString(r[:]), admin: u, container: container}
	if err := db.exec(ctx, `CREATE DATABASE "`+db.Name+`"`); err != nil {
		return nil, err
	}
	d := *u
	d.Path = "/" + db.Name
	db.DSN = d.String()
	return db, nil
}

// Drop removes the database, closing what still holds it.
func (db *DB) Drop(ctx context.Context) error {
	return db.exec(ctx, `DROP DATABASE IF EXISTS "`+db.Name+`" WITH (FORCE)`)
}

// exec runs sql as the admin user in the container. The server listens
// on 5432 inside it whatever port the host maps.
func (db *DB) exec(ctx context.Context, sql string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	pass, _ := db.admin.User.Password()
	cmd := exec.CommandContext(ctx, "docker", "exec", "-e", "PGPASSWORD="+pass, db.container,
		"psql", "-v", "ON_ERROR_STOP=1", "-h", "127.0.0.1", "-U", db.admin.User.Username(),
		"-d", strings.TrimPrefix(db.admin.Path, "/"), "-c", sql)
	if b, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("launch: %s: %w\n%s", sql, err, b)
	}
	return nil
}
