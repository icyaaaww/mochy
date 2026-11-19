// Package s3 is the blob.Store provider on an S3-compatible object store:
// the cloud form's, and single's when storage.blob_url is s3://.
//
// Every call goes through one native client of aws-sdk-go-v2 and names its
// object with key(), which puts the blob URL's prefix= in front: there is
// no second client with its own idea of the key, which once made a
// prefixed store delete and sign the bare key. Signed URLs come from a
// clone of that client's options with the public endpoint swapped in, so
// they sign with the same credentials, region and retry policy while the
// store's own calls stay on the internal endpoint.
//
// Objects are created only with If-None-Match: *, carry their verified
// SHA-256 in x-amz-meta-sha256, and up to multipartThreshold
// are buffered and verified before one PutObject; larger ones go up in
// parts whose checksums S3 verifies while the whole-object digest is
// summed here, and complete only when it matches.
package s3

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/retry"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/config"
	s3api "github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/mochyai/mochy/internal/blob"
)

// Config configures a Store.
type Config struct {
	// URL is the blob URL, s3://<bucket>?region=...&endpoint=...&prefix=...
	// (the old storage.blob_url); see parseURL for its parameters.
	// Credentials come from the AWS default chain, never from the URL.
	URL string
	// PresignEndpoint is the public endpoint signed URLs name, e.g. when the
	// store sits on a private network behind a public proxy. Empty signs
	// with the URL's endpoint. Setting it declares signed URLs reachable from
	// the public internet (Caps.PublicURLReachable): only the deployment
	// knows whether its store is reachable.
	PresignEndpoint string
}

// maxConnsPerHost bounds idle keep-alive connections to the store; the SDK
// default (10) makes bulk transfers at higher concurrency re-handshake TLS
// on most requests (the old storage.MaxConnsPerHost).
const maxConnsPerHost = 64

// codeConflict is S3's 409 for a conditional write racing another one on
// the same key. Nothing was written, so the SDK retries it.
const codeConflict = "ConditionalRequestConflict"

// Store is a blob.Store on one bucket, under an optional key prefix.
type Store struct {
	client  *s3api.Client
	signer  *s3api.PresignClient
	bucket  string
	prefix  string
	retryer aws.RetryerV2
	public  bool
}

var _ blob.Store = (*Store)(nil)

// New opens the bucket cfg.URL names. It makes no request: a bucket that
// does not exist or credentials that do not work show at the first call.
func New(ctx context.Context, cfg Config) (*Store, error) { return newStore(ctx, cfg, nil) }

// newStore is New with every request sent through wrap(client), for the
// tests that lose responses on the way back.
func newStore(ctx context.Context, cfg Config, wrap func(aws.HTTPClient) aws.HTTPClient) (*Store, error) {
	loc, err := parseURL(cfg.URL)
	if err != nil {
		return nil, err
	}
	if err := checkEndpoint("presign endpoint", cfg.PresignEndpoint); err != nil {
		return nil, err
	}
	var opts []func(*config.LoadOptions) error
	if loc.region != "" {
		opts = append(opts, config.WithRegion(loc.region))
	}
	if loc.profile != "" {
		opts = append(opts, config.WithSharedConfigProfile(loc.profile))
	}
	opts = append(opts, config.WithRetryer(func() aws.Retryer {
		return retry.AddWithErrorCodes(retry.NewStandard(), codeConflict)
	}))
	awsCfg, err := config.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("s3: load AWS config: %w", err)
	}
	// Extend the loaded client, which may carry AWS_CA_BUNDLE roots.
	hc, ok := awsCfg.HTTPClient.(*awshttp.BuildableClient)
	if !ok {
		hc = awshttp.NewBuildableClient()
	}
	var client aws.HTTPClient = hc.WithTransportOptions(func(t *http.Transport) {
		t.MaxIdleConns = maxConnsPerHost * 2
		t.MaxIdleConnsPerHost = maxConnsPerHost
	})
	if wrap != nil {
		client = wrap(client)
	}
	awsCfg.HTTPClient = client
	c := s3api.NewFromConfig(awsCfg, func(o *s3api.Options) {
		o.UsePathStyle = loc.pathStyle
		if loc.endpoint != "" {
			o.BaseEndpoint = aws.String(loc.endpoint)
		}
	})
	// Every retryer the SDK builds is a RetryerV2; tracked wraps it per call.
	retryer, ok := c.Options().Retryer.(aws.RetryerV2)
	if !ok {
		return nil, fmt.Errorf("s3: retryer %T is not an aws.RetryerV2", c.Options().Retryer)
	}
	signing := c
	if cfg.PresignEndpoint != "" {
		signing = s3api.New(c.Options(), func(o *s3api.Options) { o.BaseEndpoint = aws.String(cfg.PresignEndpoint) })
	}
	return &Store{client: c, signer: s3api.NewPresignClient(signing), bucket: loc.bucket, prefix: loc.prefix,
		retryer: retryer, public: cfg.PresignEndpoint != ""}, nil
}

// key is the object name of k in the bucket: every call names its object
// through it.
func (s *Store) key(k string) *string { return aws.String(s.prefix + k) }

// Capabilities reports signed URLs public exactly when a presign endpoint
// was configured: whether the store is reachable is a deployment fact.
func (s *Store) Capabilities() blob.Caps { return blob.Caps{PublicURLReachable: s.public} }

// tracking is a retryer that remembers whether it let an attempt be
// retried after an error that may have been written: anything but a 409
// conflict. A create refused after such a retry may be refusing the
// earlier attempt's own write.
type tracking struct {
	aws.RetryerV2
	retried *bool
}

func (r tracking) IsErrorRetryable(err error) bool {
	ok := r.RetryerV2.IsErrorRetryable(err)
	if ok && code(err) != codeConflict {
		*r.retried = true
	}
	return ok
}

// tracked is the per-call option that installs a tracking retryer.
func (s *Store) tracked(retried *bool) func(*s3api.Options) {
	return func(o *s3api.Options) { o.Retryer = tracking{RetryerV2: s.retryer, retried: retried} }
}

var errUnknownOutcome = errors.New("s3: create refused after a retry that may have written it; the outcome is unknown")
