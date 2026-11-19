package wire

import (
	"io"
	"log/slog"

	"github.com/mochyai/mochy/internal/blob"
	captureapp "github.com/mochyai/mochy/internal/capture/app"
	capturedata "github.com/mochyai/mochy/internal/capture/data"
	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/host/app"
	hostdomain "github.com/mochyai/mochy/internal/host/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// captureStack is the capture context of one process: the consent switch,
// the recording store on its own blob provider, and the use cases over
// them.
type captureStack struct {
	Consent *captureapp.Consent
	// Cache prunes the calls of owners who opted out; Run keeps it current.
	Cache *captureapp.ConsentCache
	// Recorder records the model calls the Sender it wraps passes on.
	Recorder   *captureapp.Recorder
	Upload     *captureapp.UploadTurn
	Recordings captureapp.Recordings
	Retention  captureapp.Retention
	// closer releases the recordings' blob provider; nil when it is not
	// open.
	closer io.Closer
}

// buildCapture opens the recordings' blob provider when the plan names
// one. It never fails the boot: a provider that does not open is reported
// and recordings keep no bytes, as the old server ran with its recording
// store disabled.
func buildCapture(db store.DB, plan hostdomain.DeploymentPlan, cat app.ProviderCatalog, clk kernel.Clock,
	conv captureapp.TreeOwner) *captureStack {
	var b blob.Store
	var closer io.Closer
	if plan.ExperienceBlob != "" {
		bp, err := openBlob(cat, plan.ExperienceBlob, plan.ExperienceBlobConfig())
		if err != nil {
			slog.Warn("wire: recording blob store disabled", "blob", plan.ExperienceBlob, "err", err)
		} else {
			b, closer = bp.Store, bp.Closer
		}
	}
	consentRepo := capturedata.NewConsent(db)
	recs := capturedata.NewRecordings(db, b)
	keep := plan.Cfg.ExperienceRetention
	cache := captureapp.NewConsentCache(consentRepo, capturedata.NewPrefHints(db), clk)
	return &captureStack{
		Consent:    captureapp.NewConsent(consentRepo, clk),
		Cache:      cache,
		Recorder:   captureapp.NewRecorder(recs, consentRepo, cache, clk),
		Upload:     &captureapp.UploadTurn{Store: recs, Consent: consentRepo, Trees: conv, Clock: clk, Retention: keep},
		Recordings: captureapp.Recordings{Store: recs},
		Retention:  captureapp.Retention{Store: recs, Clock: clk, Keep: keep},
		closer:     closer,
	}
}

// Record wraps the model calls' sender with the recorder; only that one
// client is wrapped, never a process-wide transport.
func (c *captureStack) Record(next egress.Sender) egress.Sender {
	return captureapp.Sender{Next: next, Rec: c.Recorder}
}

// openBlob constructs the catalog's provider of kind on cfg.
func openBlob(cat app.ProviderCatalog, kind hostdomain.BlobKind, cfg hostdomain.RawConfig) (app.BlobProvider, error) {
	open, ok := cat.Blob[kind]
	if !ok {
		return app.BlobProvider{}, app.ErrProviderNotLinked
	}
	return open(cfg)
}
