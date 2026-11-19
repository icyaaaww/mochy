package s3

import (
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"iter"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	s3api "github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/mochyai/mochy/internal/blob"
)

// Get reads the whole object in one GetObject. A span first reads the size
// with Stat, so the range is checked against the object rather than left
// to S3, which shortens an overlong range instead of refusing it.
func (s *Store) Get(ctx context.Context, key string, o blob.GetOpts) (io.ReadCloser, blob.Info, error) {
	if err := blob.ValidKey(key); err != nil {
		return nil, blob.Info{}, err
	}
	in := &s3api.GetObjectInput{Bucket: aws.String(s.bucket), Key: s.key(key)}
	var info blob.Info
	if o != blob.Whole {
		var err error
		if info, err = s.Stat(ctx, key); err != nil {
			return nil, blob.Info{}, err
		}
		off, n, err := blob.Span(info.Size, o)
		if err != nil {
			return nil, blob.Info{}, err
		}
		if n == 0 {
			return io.NopCloser(strings.NewReader("")), info, nil
		}
		in.Range = aws.String(fmt.Sprintf("bytes=%d-%d", off, off+n-1))
	}
	out, err := s.client.GetObject(ctx, in)
	if err != nil {
		return nil, blob.Info{}, readErr("get", key, err)
	}
	if o == blob.Whole {
		if info, err = objectInfo(key, aws.ToInt64(out.ContentLength), out.ContentType, out.Metadata); err != nil {
			out.Body.Close()
			return nil, blob.Info{}, err
		}
	}
	return out.Body, info, nil
}

// GetForeign reads the whole object as stored, without the digest every
// object a Store writes carries: for objects another system wrote in the
// bucket (the old system's images and memory files, which import-v0 reads).
func (s *Store) GetForeign(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := blob.ValidKey(key); err != nil {
		return nil, err
	}
	out, err := s.client.GetObject(ctx, &s3api.GetObjectInput{Bucket: aws.String(s.bucket), Key: s.key(key)})
	if err != nil {
		return nil, readErr("get", key, err)
	}
	return out.Body, nil
}

// Stat reads the object's metadata with HeadObject.
func (s *Store) Stat(ctx context.Context, key string) (blob.Info, error) {
	if err := blob.ValidKey(key); err != nil {
		return blob.Info{}, err
	}
	out, err := s.client.HeadObject(ctx, &s3api.HeadObjectInput{Bucket: aws.String(s.bucket), Key: s.key(key)})
	if err != nil {
		return blob.Info{}, readErr("stat", key, err)
	}
	return objectInfo(key, aws.ToInt64(out.ContentLength), out.ContentType, out.Metadata)
}

// objectInfo is key's Info from a response's headers. An object without a valid
// digest is only accepted in the staging namespace for legacy uploads.
func objectInfo(key string, size int64, ct *string, meta map[string]string) (blob.Info, error) {
	i := blob.Info{Key: key, Size: size, ContentType: aws.ToString(ct)}
	if blob.IsStagingKey(key) && meta[metaSHA256] == "" {
		return i, nil
	}
	b, err := hex.DecodeString(meta[metaSHA256])
	if err != nil || len(b) != len(i.SHA256) {
		return blob.Info{}, fmt.Errorf("s3: object %q has no valid x-amz-meta-%s", key, metaSHA256)
	}
	copy(i.SHA256[:], b)
	return i, nil
}

// Delete removes the object; S3 answers a missing key with success.
func (s *Store) Delete(ctx context.Context, key string) error {
	if err := blob.ValidKey(key); err != nil {
		return err
	}
	_, err := s.client.DeleteObject(ctx, &s3api.DeleteObjectInput{Bucket: aws.String(s.bucket), Key: s.key(key)})
	if err != nil {
		return fmt.Errorf("s3: delete %q: %w", key, err)
	}
	return nil
}

// List pages through the objects under prefix, handing back keys without
// the store's own prefix.
func (s *Store) List(ctx context.Context, prefix string) iter.Seq2[blob.ListEntry, error] {
	return func(yield func(blob.ListEntry, error) bool) {
		p := s3api.NewListObjectsV2Paginator(s.client, &s3api.ListObjectsV2Input{
			Bucket: aws.String(s.bucket), Prefix: s.key(prefix),
		})
		for p.HasMorePages() {
			page, err := p.NextPage(ctx)
			if err != nil {
				yield(blob.ListEntry{}, fmt.Errorf("s3: list %q: %w", prefix, err))
				return
			}
			for _, obj := range page.Contents {
				k, _ := strings.CutPrefix(aws.ToString(obj.Key), s.prefix)
				if !yield(blob.ListEntry{Key: k, Size: aws.ToInt64(obj.Size)}, nil) {
					return
				}
			}
		}
	}
}
