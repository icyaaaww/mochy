package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/cloudwego/eino/schema"

	filesapp "github.com/mochyai/mochy/internal/files/app"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/resourceuri"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/tools/domain"
)

// Space is the owner's cloud space as the cloud tools reach it, acting as
// the owner's user; files' Space satisfies it.
type Space interface {
	Walk(ctx context.Context, owner kernel.OwnerID, p filesdomain.Path, fn func(filesdomain.EntryView) error) error
	Read(ctx context.Context, owner kernel.OwnerID, p filesdomain.Path, offset, length int64) (filesdomain.EntryView, io.ReadCloser, error)
	Stat(ctx context.Context, owner kernel.OwnerID, p filesdomain.Path) (filesdomain.EntryView, error)
	Put(ctx context.Context, owner kernel.OwnerID, p filesdomain.Path, data []byte, mediaType string,
		check func(context.Context, store.Tx) error) (filesdomain.EntryView, error)
	Delete(ctx context.Context, owner kernel.OwnerID, p filesdomain.Path,
		check func(context.Context, store.Tx) error) error
	URL(ctx context.Context, owner kernel.OwnerID, p filesdomain.Path) (filesapp.Signed, filesdomain.EntryView, error)
}

var _ Space = (*filesapp.Space)(nil)

// CloudDeps are what the cloud and object tools need. MaxFileSize bounds
// one transferred file (the old storage.max_file_size); Delete registers
// delete_object, which the old deployment never turned on.
type CloudDeps struct {
	Space        Space
	Images       ImageStore
	Conversation ConversationImages
	Clock        kernel.Clock
	MaxFileSize  int64
	Delete       bool
}

// CloudTools returns cloud_pull, cloud_push and cloud_tree, in the file
// group as the old runner group held them, and the s3 group's
// get_download_url and get_object_info (and delete_object when d.Delete).
func CloudTools(d CloudDeps) []toolrt.Tool {
	ts := []toolrt.Tool{cloudPull(d), cloudPush(d), cloudTree(d), getDownloadURL(d), getObjectInfo(d)}
	if d.Delete {
		ts = append(ts, deleteObject(d))
	}
	return ts
}

// cloudTraits are a transfer's: rerun on takeover (it moves the same
// files again), and a slow one goes to the background, where it runs on
// in this process, or starts there when asked (old tools/background.go).
func cloudTraits() tool.Traits {
	t := pure(GroupFS, tool.No, tool.Needs{World: true})
	t.Yieldable = tool.Yes
	return t
}

// startsInBackground are the tools that honour run_in_background: such a
// call goes to the background as soon as it starts. The web tools move
// on their own or by send-now only (old tools/background.go).
func startsInBackground(name tool.ToolName) bool {
	return name == domain.ToolCloudPull || name == domain.ToolCloudPush
}

const (
	cloudPullDesc = "Sync files from cloud storage or pull a lossless conversation attachment (attachment:/<node_id>/<n>) " +
		"to the active environment. Cloud storage sync supports single files or recursive directories and skips files " +
		"with matching size and SHA-256 content hash. Conversation attachments pull the lossless original file into " +
		"/attachments (or dest) for cropping, resizing, or full-resolution inspection. An environment is auto-created on first call."
	cloudPushDesc = "Sync files from the active environment to cloud storage. Supports single files or recursive " +
		"directories. Incremental: skips files with matching size and SHA-256 content hash. Paths under " +
		"/cloud/ auto-map to cloud relative paths. An environment is auto-created on first call."
	cloudTreeDesc   = "View cloud storage files in a tree structure with sizes. Supports path prefix filter and depth limit."
	runInBackground = "Start in the background immediately."
)

// PullOutput is cloud_pull's result (old CloudPullOutput).
type PullOutput struct {
	Dest           string `json:"dest"`
	New            int    `json:"new"`
	Updated        int    `json:"updated"`
	Unchanged      int    `json:"unchanged"`
	Errors         int    `json:"errors,omitempty"`
	Details        string `json:"details,omitempty"`
	CreatedEnvID   string `json:"created_env_id,omitempty"`
	CreatedEnvInfo string `json:"created_env_info,omitempty"`
}

// PushOutput is cloud_push's result (old CloudPushOutput).
type PushOutput struct {
	CloudPath string `json:"cloud_path"`
	New       int    `json:"new"`
	Updated   int    `json:"updated"`
	Unchanged int    `json:"unchanged"`
	Details   string `json:"details,omitempty"`
}

// resultJSON is v as the old tools marshalled it: compact, HTML not escaped.
func resultJSON(v any) (string, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSuffix(b.String(), "\n"), nil
}

func cloudPull(d CloudDeps) outcomeTool {
	return outcomeTool{
		info: info(domain.ToolCloudPull, cloudPullDesc+domain.SpillNote+domain.AutoBackgroundNote, map[string]*schema.ParameterInfo{
			"path":                 str("cloud relative path (file or dir), empty to sync all user files, or an attachment:/<node_id>/<n> conversation attachment URI"),
			"dest":                 str("destination directory in environment. Default: /cloud for cloud files, /attachments for attachment:/ URIs"),
			domain.RunInBackground: boolean(runInBackground),
		}),
		traits: cloudTraits(),
		run: func(ctx context.Context, sc toolrt.Scope, args string) (toolrt.Outcome, error) {
			var in struct{ Path, Dest string }
			if err := decode(args, &in); err != nil {
				return errorOutcome(err), nil
			}
			out, err := newTransfer(ctx, d, sc).pull(in.Path, in.Dest)
			if err != nil {
				return settle(ctx, err)
			}
			text, err := resultJSON(out)
			if err != nil {
				return toolrt.Outcome{}, err
			}
			// A transfer keeps its counts when some files failed; the
			// execution still ends failed (old SetOutcome "failed").
			o := textOutcome(text)
			o.Failed = out.Errors > 0
			return o, nil
		},
	}
}

func cloudPush(d CloudDeps) outcomeTool {
	return outcomeTool{
		info: info(domain.ToolCloudPush, cloudPushDesc+domain.SpillNote+domain.AutoBackgroundNote, map[string]*schema.ParameterInfo{
			"path":                 str("environment path to push (file or dir)"),
			"dest":                 str("cloud relative path. Default: auto-infer from path (strip /cloud/ prefix)"),
			domain.RunInBackground: boolean(runInBackground),
		}, "path"),
		traits: cloudTraits(),
		run: func(ctx context.Context, sc toolrt.Scope, args string) (toolrt.Outcome, error) {
			var in struct{ Path, Dest string }
			if err := decode(args, &in); err != nil {
				return errorOutcome(err), nil
			}
			out, err := newTransfer(ctx, d, sc).push(in.Path, in.Dest)
			if err != nil {
				return settle(ctx, err)
			}
			text, err := resultJSON(out)
			if err != nil {
				return toolrt.Outcome{}, err
			}
			return textOutcome(text), nil
		},
	}
}

// cloudPrefix is a cloud path as a prefix of the user's space: "" is the
// root. It is written relative to the space, or as a space reference
// (space:/<path>) read by its grammar; a name whose colon makes no
// registered scheme and is not followed by '/', such as report:2026.pdf,
// is relative. Any other reference, a mistyped or retired scheme written
// as one (spaec:/out, files://docs) included, and a path that is not a
// cloud path, is refused.
func cloudPrefix(p string) (filesdomain.Path, error) {
	ref, err := resourceuri.Parse(p)
	_, afterColon, _ := strings.Cut(p, ":")
	switch {
	case errors.Is(err, resourceuri.ErrUnknownScheme) && !strings.HasPrefix(afterColon, "/"): // a relative name
	case err != nil:
		return filesdomain.Path{}, err
	case ref.Kind == resourceuri.KindSpace:
		return filesdomain.ParseDir(ref.Path)
	case ref.Kind != resourceuri.KindPath:
		return filesdomain.Path{}, fmt.Errorf("%w: %s is not a cloud path", filesdomain.ErrInvalidPath, p)
	}
	return filesdomain.ParseDir(strings.Trim(p, "/"))
}

func cloudTree(d CloudDeps) fn {
	t := pure(GroupFS, tool.Yes, tool.Needs{})
	t.NoSpill = true // the tree bounds itself, as the old tool's did
	return fn{
		info: info(domain.ToolCloudTree, cloudTreeDesc, map[string]*schema.ParameterInfo{
			"path":  str("cloud relative path. Empty = root"),
			"depth": integer("max tree depth. 0 = unlimited"),
		}),
		traits: t,
		run: func(ctx context.Context, sc toolrt.Scope, args string) (string, error) {
			var in struct {
				Path  string
				Depth int
			}
			if err := decode(args, &in); err != nil {
				return "", err
			}
			p, err := cloudPrefix(in.Path)
			if err != nil {
				return "", err
			}
			if err := sc.PathPolicy.Check(toolrt.PathSpaceCloud, toolrt.PathRead, p.String()); err != nil {
				return "", err
			}
			var files []domain.CloudFile
			err = d.Space.Walk(ctx, sc.Owner, p, func(e filesdomain.EntryView) error {
				if err := sc.PathPolicy.Check(toolrt.PathSpaceCloud, toolrt.PathRead, e.Path.String()); err != nil {
					return nil
				}
				files = append(files, domain.CloudFile{Path: e.Path.String(), Size: e.Size})
				return nil
			})
			if err != nil {
				return "", fmt.Errorf("list cloud files: %w", err)
			}
			tree, _ := domain.CloudTree(files, in.Depth)
			return tree, nil
		},
	}
}

// objectTraits are an object tool's: in the s3 group, needing no execution
// world; results are small, never saved to the environment.
func objectTraits(concurrent tool.Tri) tool.Traits {
	t := pure(domain.GroupS3, concurrent, tool.Needs{})
	t.NoSpill = true
	return t
}

// objectPath is the old resolveUserS3Key: a safe key, the owner's prefix
// taken off when it has one, as a path of the owner's space.
func objectPath(sc toolrt.Scope, args string, op toolrt.PathOp) (filesdomain.Path, error) {
	var a s3KeyArgs
	if err := decode(args, &a); err != nil {
		return filesdomain.Path{}, err
	}
	key := a.S3Key
	if !filesdomain.SafeKey(key) {
		return filesdomain.Path{}, fmt.Errorf("unsafe S3 key: %s", key)
	}
	p, err := filesdomain.ParsePath(strings.TrimPrefix(key, filesdomain.OwnerPrefix(sc.Owner)))
	if err != nil {
		return filesdomain.Path{}, err
	}
	return p, sc.PathPolicy.Check(toolrt.PathSpaceCloud, op, p.String())
}

type s3KeyArgs struct {
	S3Key string `json:"s3_key"`
}

func getDownloadURL(d CloudDeps) fn {
	return fn{
		info: info(domain.ToolGetDownloadURL, "Generate a presigned download URL for an S3 file", map[string]*schema.ParameterInfo{
			"s3_key": str("file path in cloud storage (e.g. test.txt or images/photo.png). User prefix is auto-added if missing."),
		}, "s3_key"),
		traits: objectTraits(tool.Yes),
		run: func(ctx context.Context, sc toolrt.Scope, args string) (string, error) {
			p, err := objectPath(sc, args, toolrt.PathRead)
			if err != nil {
				return "", err
			}
			s, _, err := d.Space.URL(ctx, sc.Owner, p)
			if err != nil {
				return "", fmt.Errorf("generate signed URL: %w", err)
			}
			secs := int((s.ExpiresAt.Sub(d.Clock.Now()) + time.Second/2) / time.Second)
			return resultJSON(struct {
				URL       string `json:"url"`
				ExpiresIn int    `json:"expires_in"`
			}{s.URL, secs})
		},
	}
}

func getObjectInfo(d CloudDeps) fn {
	return fn{
		info: info(domain.ToolGetObjectInfo, "Get metadata (size, content type, modification time) for an S3 object", map[string]*schema.ParameterInfo{
			"s3_key": str("file path in cloud storage to inspect. User prefix is auto-added if missing."),
		}, "s3_key"),
		traits: objectTraits(tool.Yes),
		run: func(ctx context.Context, sc toolrt.Scope, args string) (string, error) {
			p, err := objectPath(sc, args, toolrt.PathRead)
			if err != nil {
				return "", err
			}
			v, err := d.Space.Stat(ctx, sc.Owner, p)
			if err != nil {
				return "", fmt.Errorf("get object info: %w", err)
			}
			mod := ""
			if !v.Modified.IsZero() {
				mod = v.Modified.Format(time.RFC3339)
			}
			return resultJSON(struct {
				Key         string `json:"key"`
				Size        int64  `json:"size"`
				ContentType string `json:"content_type"`
				ModTime     string `json:"mod_time"`
			}{filesdomain.OwnerPrefix(sc.Owner) + p.String(), v.Size, v.MediaType, mod})
		},
	}
}

func deleteObject(d CloudDeps) fn {
	return fn{
		info: info(domain.ToolDeleteObject, "Delete an object from S3 storage", map[string]*schema.ParameterInfo{
			"s3_key": str("file path in cloud storage to delete. User prefix is auto-added if missing."),
		}, "s3_key"),
		traits: objectTraits(tool.No),
		run: func(ctx context.Context, sc toolrt.Scope, args string) (string, error) {
			p, err := objectPath(sc, args, toolrt.PathWrite)
			if err != nil {
				return "", err
			}
			check := sc.PathPolicy.CheckCommitFunc(toolrt.WriteCommit{Space: toolrt.PathSpaceCloud, Target: p.String()})
			if err := d.Space.Delete(ctx, sc.Owner, p, check); err != nil {
				return "", fmt.Errorf("delete object: %w", err)
			}
			return `{"success":true}`, nil
		},
	}
}
