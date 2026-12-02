package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	filesapp "github.com/mochyai/mochy/internal/files/app"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/resourceuri"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/tools/domain"
)

var (
	errCloudUnavailable = errors.New("the cloud space is not available")
	errCloudNoSpaceID   = errors.New("cloud space identity is unavailable")
)

// cloudFile is a resolved path in the owner's cloud space together with its
// witness identity ("space:<space_id>", rel_path) and in-process lock.
type cloudFile struct {
	space   CloudSpace
	owner   kernel.OwnerID
	path    filesdomain.Path
	display string
	world   string
	run     kernel.RunID
	op      *fileOp
	policy  *toolrt.PathPolicy
}

// openCloudFile checks the space file ref names, resolves the owner's
// persistent space ID, and takes the path's operation lock; the caller calls
// unlock.
func openCloudFile(ctx context.Context, space CloudSpace, sc toolrt.Scope, display string, ref resourceuri.Parsed, isRead bool) (cloudFile, func(), error) {
	if space == nil {
		return cloudFile{}, nil, errCloudUnavailable
	}
	if ref.Dir {
		if isRead {
			return cloudFile{}, nil, domain.SpaceDirError(display, ref.Path)
		}
		return cloudFile{}, nil, domain.DirError(display)
	}
	p, err := filesdomain.ParsePath(ref.Path)
	if err != nil {
		return cloudFile{}, nil, err
	}
	opKind := toolrt.PathWrite
	if isRead {
		opKind = toolrt.PathRead
	}
	if err := sc.PathPolicy.Check(toolrt.PathSpaceCloud, opKind, p.String()); err != nil {
		return cloudFile{}, nil, err
	}
	spaceID, err := space.SpaceID(ctx, sc.Owner)
	if err != nil {
		return cloudFile{}, nil, err
	}
	if spaceID == "" {
		return cloudFile{}, nil, errCloudNoSpaceID
	}
	world := cloudWorldKey(spaceID)
	op, unlock := lockFile(world, p.String())
	return cloudFile{
		space:   space,
		owner:   sc.Owner,
		path:    p,
		display: resourceuri.FormatSpace(p.String()),
		world:   world,
		run:     sc.Run,
		op:      op,
		policy:  sc.PathPolicy,
	}, unlock, nil
}

func (f cloudFile) state(tok filesdomain.EntryToken) *tool.FileState {
	return &tool.FileState{World: f.world, Path: f.path.String(), Version: string(tok)}
}

func (f cloudFile) witness(sc toolrt.Scope) (tool.FileState, error) {
	return domain.Witness(sc.Files, f.world, f.path.String())
}

func (f cloudFile) writeBase(sc toolrt.Scope) (tool.FileState, error) {
	return writeBaseOf(sc, f.world, f.path.String(), f.run, f.op)
}

func (f cloudFile) wrote(base tool.FileState, s *tool.FileState, err error) {
	recordWrite(f.op, f.run, base, s, err)
}

func (f cloudFile) saw(tok filesdomain.EntryToken, text string) {
	recordSeen(f.world, f.path.String(), string(tok), text)
}

func (f cloudFile) seenAt(v string) *domain.SeenText {
	return lookupSeen(f.world, f.path.String(), v)
}

func (f cloudFile) notExist() error {
	//lint:ignore ST1005 model-facing guidance text, worded as the model reads it
	return fmt.Errorf("File does not exist: %s", f.display)
}

// stat describes the cloud entry; exists is false when absent.
func (f cloudFile) stat(ctx context.Context) (filesdomain.EntryView, bool, error) {
	v, err := f.space.Stat(ctx, f.owner, f.path)
	if errors.Is(err, filesdomain.ErrNotFound) {
		return filesdomain.EntryView{}, false, nil
	}
	return v, err == nil, err
}

// readRaw streams up to MaxFileBytes+1 bytes of the cloud entry together with
// its EntryView; exists is false when absent.
func (f cloudFile) readRaw(ctx context.Context) ([]byte, filesdomain.EntryView, bool, error) {
	v, rc, err := f.space.Read(ctx, f.owner, f.path, 0, filesapp.WholeFile)
	if errors.Is(err, filesdomain.ErrNotFound) {
		return nil, filesdomain.EntryView{}, false, nil
	}
	if err != nil {
		return nil, filesdomain.EntryView{}, false, err
	}
	defer rc.Close()
	if v.Size > domain.MaxFileBytes {
		return nil, v, true, nil
	}
	b, err := io.ReadAll(io.LimitReader(rc, domain.MaxFileBytes+1))
	if err != nil {
		return nil, filesdomain.EntryView{}, false, err
	}
	return b, v, true, nil
}

// cloudPutRefused reports a definite pre-commit refusal from PutExpected where
// the entry was not published, so earlier baselines remain intact.
func cloudPutRefused(err error) bool {
	return errors.Is(err, filesdomain.ErrVersionConflict) || errors.Is(err, toolrt.ErrPathDenied) ||
		errors.Is(err, filesdomain.ErrProtectedPrefix) ||
		errors.Is(err, filesdomain.ErrInvalidPath) ||
		errors.Is(err, filesdomain.ErrInvalidDeclaration) ||
		errors.Is(err, filesdomain.ErrTooLarge) ||
		errors.Is(err, filesdomain.ErrNotFound)
}

// putExpected commits data via strict CAS (expected == "" creates only when
// absent). An ambiguous failure returns a NotConfirmedError with an Invalid
// FileState so every earlier baseline of the file is voided.
func (f cloudFile) putExpected(ctx context.Context, data []byte, expected filesdomain.EntryToken, create bool) (*tool.FileState, error) {
	mt := domain.UploadMediaType(f.path.Base(), data)
	v, err := f.space.PutExpected(ctx, f.owner, f.path, data, mt, expected, f.policy.CheckCommit)
	switch {
	case err == nil:
		f.saw(v.Token, domain.NormalizeText(string(data)))
		return f.state(v.Token), nil
	case cloudPutRefused(err):
		return nil, err
	}
	s := f.state("")
	s.Invalid = true
	return s, &domain.NotConfirmedError{Create: create, Path: f.display, Err: err}
}

// readCloudSpace reads a space file and returns a real FileState Witness
// bound to (space_id, rel_path, entry_token).
func readCloudSpace(ctx context.Context, images ImageStore, space CloudSpace, sc toolrt.Scope, display string, ref resourceuri.Parsed, offset, limit int) (
	fileOutput, *tool.FileState, error) {
	f, unlock, err := openCloudFile(ctx, space, sc, display, ref, true)
	if err != nil {
		return fileOutput{}, nil, err
	}
	defer unlock()
	b, v, exists, err := f.readRaw(ctx)
	switch {
	case err != nil:
		return fileOutput{}, nil, err
	case !exists:
		return fileOutput{}, nil, f.notExist()
	case v.Size > domain.MaxFileBytes:
		return fileOutput{}, nil, domain.FileTooLargeError(v.Size)
	case int64(len(b)) > domain.MaxFileBytes:
		return fileOutput{}, nil, domain.FileTooLargeError(int64(len(b)))
	}
	if isImagePath(f.path.String(), b) {
		out, err := fitAndStoreImage(ctx, images, sc.Owner, f.display, b)
		if err != nil {
			return fileOutput{}, nil, err
		}
		return out, f.state(v.Token), nil
	}
	text, err := readable(f.display, b, limit)
	if err != nil {
		return fileOutput{}, nil, err
	}
	f.saw(v.Token, text)
	if w, err := f.witness(sc); err == nil && domain.RepeatRead(w, offset, limit, string(v.Token)) {
		return fileOutput{text: domain.RepeatReadText}, nil, nil
	}
	pg, err := domain.RenderPage(f.display, text, offset, limit)
	if err != nil || pg.PastEnd {
		return fileOutput{text: pg.Text}, nil, err
	}
	s := f.state(v.Token)
	s.ReadOffset, s.ReadLimit, s.Truncated = offset, limit, pg.Cut
	return fileOutput{text: pg.Text}, s, nil
}

// writeCloud creates a new cloud file (Expected == "") or replaces an existing
// one guarded strictly by the model's Witness token, preserving CRLF endings.
func writeCloud(ctx context.Context, space CloudSpace, sc toolrt.Scope, display string, ref resourceuri.Parsed, content string) (string, *tool.FileState, error) {
	f, unlock, err := openCloudFile(ctx, space, sc, display, ref, false)
	if err != nil {
		return "", nil, err
	}
	defer unlock()
	st, exists, err := f.stat(ctx)
	if err != nil {
		return "", nil, err
	}
	if !exists {
		s, err := f.putExpected(ctx, []byte(content), "", true)
		if errors.Is(err, filesdomain.ErrVersionConflict) {
			return "", nil, errModified
		}
		if err != nil {
			return "", s, err
		}
		return "File created successfully at: " + f.display + domain.FileStateCurrent, s, nil
	}
	w, err := f.writeBase(sc)
	switch {
	case err != nil:
		return "", nil, err
	case w.Version != string(st.Token):
		return "", nil, errModified
	}
	data := content
	if st.Size <= domain.MaxFileBytes {
		cur, v, exists, err := f.readRaw(ctx)
		switch {
		case err != nil:
			return "", nil, err
		case !exists || w.Version != string(v.Token):
			return "", nil, errModified
		}
		if v.Size <= domain.MaxFileBytes && int64(len(cur)) <= domain.MaxFileBytes {
			if domain.NormalizeText(string(cur)) == content {
				return domain.NoChangesText(f.display), nil, nil
			}
			data = domain.WithLineEndings(string(cur), content)
		}
	}
	s, err := f.putExpected(ctx, []byte(data), filesdomain.EntryToken(w.Version), false)
	f.wrote(w, s, err)
	if errors.Is(err, filesdomain.ErrVersionConflict) {
		return "", nil, errModified
	}
	if err != nil {
		return "", s, err
	}
	return "The file " + f.display + " has been updated successfully." + domain.FileStateCurrent, s, nil
}

// editCloud applies exact string replacement to a cloud-space file, keeping
// world Edit's semantics: on external change it re-matches against the latest
// content, reports the external diff, and commits with Expected = latest token.
func editCloud(ctx context.Context, space CloudSpace, sc toolrt.Scope, a editArgs, ref resourceuri.Parsed) (string, *tool.FileState, error) {
	f, unlock, err := openCloudFile(ctx, space, sc, a.FilePath, ref, false)
	if err != nil {
		return "", nil, err
	}
	defer unlock()
	st, exists, err := f.stat(ctx)
	switch {
	case err != nil:
		return "", nil, err
	case !exists && a.OldString != "":
		return "", nil, f.notExist()
	case !exists:
		s, err := f.putExpected(ctx, []byte(a.NewString), "", true)
		if errors.Is(err, filesdomain.ErrVersionConflict) {
			return "", nil, errModified
		}
		if err != nil {
			return "", s, err
		}
		return editedText(f.display, false, ""), s, nil
	case st.Size > domain.MaxFileBytes:
		return "", nil, domain.EditTooLargeError(st.Size)
	}
	raw, v, exists, err := f.readRaw(ctx)
	switch {
	case err != nil:
		return "", nil, err
	case !exists:
		return "", nil, f.notExist()
	case v.Size > domain.MaxFileBytes:
		return "", nil, domain.EditTooLargeError(v.Size)
	case int64(len(raw)) > domain.MaxFileBytes:
		return "", nil, domain.EditTooLargeError(int64(len(raw)))
	case domain.IsUTF16(raw):
		return "", nil, domain.EditUTF16Error(f.display)
	case domain.IsBinary(raw):
		return "", nil, domain.EditBinaryError(f.display)
	}
	content := domain.NormalizeText(string(raw))
	if a.OldString == "" && strings.TrimSpace(content) != "" {
		return "", nil, domain.ErrFileExists
	}
	w, err := f.writeBase(sc)
	if err != nil {
		return "", nil, err
	}
	notice := ""
	if w.Version != string(v.Token) {
		notice = domain.ChangedNotice(f.seenAt(w.Version), content)
	}
	out := a.NewString
	if a.OldString != "" {
		req := domain.EditRequest{Path: f.display, Old: a.OldString, New: a.NewString, All: a.ReplaceAll}
		if out, err = domain.Replace(content, req); err != nil {
			var ee *domain.EditError
			if errors.As(err, &ee) {
				ee.Notice = notice
			}
			return "", nil, err
		}
		if out == content {
			return withNotice(domain.NoChangesText(f.display), notice), nil, nil
		}
		out = domain.WithLineEndings(string(raw), out)
	}
	s, err := f.putExpected(ctx, []byte(out), v.Token, false)
	f.wrote(w, s, err)
	if errors.Is(err, filesdomain.ErrVersionConflict) {
		return "", nil, errModified
	}
	if err != nil {
		return "", s, err
	}
	return editedText(f.display, a.ReplaceAll, notice), s, nil
}
