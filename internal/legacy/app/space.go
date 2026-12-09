package app

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"slices"
	"strings"

	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// Space is the owner's cloud space the import copies the old one into:
// files' Space.
type Space interface {
	Put(ctx context.Context, owner kernel.OwnerID, p filesdomain.Path, data []byte, mediaType string,
		check func(context.Context, store.Tx) error) (filesdomain.EntryView, error)
	MakeFolder(ctx context.Context, owner kernel.OwnerID, p filesdomain.Path) error
}

// folderMarks end an old folder marker's key: the object store kept the
// '/', the old file store escaped it.
var folderMarks = []string{"/", "__0x2f__"}

// space copies the user's old cloud space outside the memory root, which
// memory restores, into the owner's: every object as a file at its path,
// every folder marker as a folder. With auth off the old prefix u/ also
// held the other users' u/<id>/, which are theirs. A path the new space
// cannot hold, or a file over its size limit, fails alone.
func (u *Import) space(ctx context.Context, rep *Report, owner kernel.OwnerID, user string, users []string) error {
	root := userRoot(user)
	keys, err := u.d.Blobs.List(ctx, root)
	if err != nil {
		return err
	}
	slices.Sort(keys)
	for _, k := range keys {
		rel := strings.TrimPrefix(k, root)
		if rel == "" || strings.HasPrefix(k, memoryRoot(user)) || otherUsers(user, users, rel) {
			continue
		}
		if err := u.spaceKey(ctx, rep, owner, user, k, rel); err != nil {
			return err
		}
	}
	return nil
}

func (u *Import) spaceKey(ctx context.Context, rep *Report, owner kernel.OwnerID, user, key, rel string) error {
	for _, mark := range folderMarks {
		if dir, ok := strings.CutSuffix(rel, mark); ok {
			p, err := filesdomain.ParsePath(dir)
			if err != nil {
				rep.problem(user, "folder "+key, err.Error())
				return nil
			}
			err = u.d.Space.MakeFolder(ctx, owner, p)
			switch {
			case errors.Is(err, filesdomain.ErrInvalidPath), errors.Is(err, filesdomain.ErrProtectedPrefix):
				rep.problem(user, "folder "+key, err.Error())
			case err != nil:
				return err
			default:
				rep.CloudFolders++
			}
			return nil
		}
	}
	p, err := filesdomain.ParsePath(rel)
	if err != nil {
		rep.problem(user, "cloud file "+key, err.Error())
		return nil
	}
	data, err := u.d.Blobs.Get(ctx, key)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // listed, then gone: nothing to copy
	}
	if err != nil {
		return err
	}
	_, err = u.d.Space.Put(ctx, owner, p, data, http.DetectContentType(data), nil)
	switch {
	case errors.Is(err, filesdomain.ErrTooLarge), errors.Is(err, filesdomain.ErrInvalidPath), errors.Is(err, filesdomain.ErrProtectedPrefix):
		rep.problem(user, "cloud file "+key, err.Error())
	case err != nil:
		return err
	default:
		rep.CloudFiles++
	}
	return nil
}

// userRoot is the old cloud space of user: u/<user>/, u/ with auth off.
func userRoot(user string) string {
	if user == "" {
		return "u/"
	}
	return "u/" + user + "/"
}

// blobUser is the old user id that owns key under u/. With auth off u/ is
// the user's own root, so a first segment is a folder unless the database
// names it as a user; under OIDC each u/<sub>/ prefix is that user's
// cloud space, while top-level objects, root folder markers and u/.agents/
// came from auth-off writes.
func blobUser(key string, oidc bool, sqlUsers map[string]bool) (string, bool) {
	rest, ok := strings.CutPrefix(key, "u/")
	if !ok || rest == "" {
		return "", false
	}
	first, after, found := strings.Cut(rest, "/")
	if !found {
		return "", true
	}
	if first == "" {
		return "", false
	}
	if after == "" || first == ".agents" || (!oidc && !sqlUsers[first]) {
		return "", true
	}
	return first, true
}

// otherUsers reports whether rel, below the auth-off root u/, lies in
// another old user's u/<id>/.
func otherUsers(user string, users []string, rel string) bool {
	if user != "" {
		return false
	}
	first, _, found := strings.Cut(rel, "/")
	return found && first != "" && slices.Contains(users, first)
}
