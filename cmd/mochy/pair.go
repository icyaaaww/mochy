package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/machine/domain"
	"github.com/mochyai/mochy/internal/machine/proto"
)

var httpClient = &http.Client{Timeout: 30 * time.Second}

// Pairing timings; variables so tests can shorten them.
var (
	pollInterval = 2 * time.Second
	// defaultPairTTL applies when the server announces no expiry; the server
	// still decides, by answering 404 once the code is gone.
	defaultPairTTL = 10 * time.Minute
)

// stdin is read by the local confirmation prompt; tests replace it.
var stdin io.Reader = os.Stdin

type pairOptions struct {
	yes     bool   // skip the local confirmation prompt (requires account)
	account string // expected account; pairing stops if the code was confirmed by another
}

func (o pairOptions) check() error {
	if o.yes && o.account == "" {
		// Without it, whoever enters the code first would get this computer.
		return errors.New("--yes requires --account, so a code entered by someone else is refused")
	}
	return nil
}

// pair registers a new key with server and saves the pairing once the web
// user confirmed. It returns what was saved.
func pair(ctx context.Context, server string, opts pairOptions) (*config, ed25519.PrivateKey, error) {
	if err := opts.check(); err != nil {
		return nil, nil, err
	}
	server, err := normalizeServer(server)
	if err != nil {
		return nil, nil, err
	}
	key, err := newKey()
	if err != nil {
		return nil, nil, err
	}
	pub := key.Public().(ed25519.PublicKey)
	hostname, _ := os.Hostname()

	var start proto.PairStartResponse
	if err := postJSON(ctx, apiURL(server, proto.PathPairStart), proto.PairStartRequest{
		PublicKey: pub, Hostname: hostname, OS: runtime.GOOS, Arch: runtime.GOARCH, ClientVersion: version,
	}, &start); err != nil {
		return nil, nil, fmt.Errorf("start pairing: %w", err)
	}
	ttl := time.Duration(start.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = defaultPairTTL
	}

	u := newUI(os.Stdout)
	copied := ""
	if copyToClipboard(start.Code) == nil {
		copied = " " + u.dim("(copied to clipboard)")
	}
	u.printf("\n%s %s\n\n", u.bold("Pair this computer with"), u.cyan(server))
	u.printf("  %s  %s%s\n", u.dim("One-time code"), u.badge(start.Code), copied)
	u.printf("  %s    %s\n\n", u.dim("Fingerprint"), domain.FingerprintOf(domain.PublicKey(pub)))
	// The verify URL carries a secret: it goes to the browser, never to the
	// screen, so nobody watching can confirm it for their own account.
	opened := start.VerifyURL != "" && openBrowser(start.VerifyURL) == nil
	switch {
	case opened:
		u.printf("Opened the confirmation page in your browser.\nCheck that it shows this fingerprint, then confirm there.\n")
		if start.DevicesURL != "" {
			u.printf("%s\n", u.dim("If it did not open, open "+start.DevicesURL+" and enter the code."))
		} else {
			u.printf("%s\n", u.dim("If it did not open, enter the code on your devices page."))
		}
	case start.DevicesURL != "":
		u.printf("Open %s and enter the code.\n", u.cyan(start.DevicesURL))
	default:
		u.printf("Open %s → Settings → Devices → Add device, and enter the code.\n", u.cyan(server))
	}
	u.printf("\n")

	deadline := time.Now().Add(ttl)
	wait := u.wait("Waiting for confirmation", deadline)
	poll, err := waitConfirmed(ctx, server, start.PairID, key, deadline, wait.problem)
	wait.end()
	if err != nil {
		return nil, nil, err
	}

	u.printf("%sThis computer will be connected to account %s as %s.\n", u.okMark(),
		u.bold(strconv.Quote(poll.AccountLabel)), u.bold(strconv.Quote(poll.MachineName)))
	u.printf("%s%s\n", u.warnMark(), u.yellow("Agents in conversations that mount this machine can run any command as you."))
	if opts.account != "" && poll.AccountLabel != opts.account {
		return nil, nil, fmt.Errorf("pairing refused: confirmed by account %q, expected %q", poll.AccountLabel, opts.account)
	}
	// A typed code may have been read off this screen and entered by someone
	// else, so the owner of this computer decides. Through the link only the
	// browser this client opened can have confirmed.
	viaOwnLink := opened && poll.ConfirmedVia == proto.PairViaLink
	if !viaOwnLink && !opts.yes && !confirm(u.bold("Continue? [y/N] ")) {
		return nil, nil, errors.New("pairing cancelled")
	}

	var fin proto.PairFinalizeResponse
	req := proto.PairSignedRequest{PairID: start.PairID, Sig: ed25519.Sign(key, domain.PairSigningBytes(domain.PairingID(start.PairID), domain.PairActionFinalize))}
	if err := postJSON(ctx, apiURL(server, proto.PathPairFinalize), req, &fin); err != nil {
		return nil, nil, fmt.Errorf("finalize pairing: %w", err)
	}
	cfg := &config{Server: server, MachineID: fin.MachineID, Name: poll.MachineName}
	if err := commitPairing(cfg, key); err != nil {
		return nil, nil, fmt.Errorf("paired as %s but could not save it (revoke it in Settings → Devices and pair again): %w", fin.MachineID, err)
	}
	u.printf("\n%sPaired as %s %s\n", u.okMark(), u.bold(strconv.Quote(cfg.Name)), u.dim("("+fin.MachineID+")"))
	return cfg, key, nil
}

// waitConfirmed polls until the web user confirmed the code. Transient
// failures (network, 5xx, 429) are retried until the deadline; anything else
// means the pairing is gone and is returned.
//
// report hears the first failure of a run of transient ones, and nil once
// polling works again.
func waitConfirmed(ctx context.Context, server, pairID string, key ed25519.PrivateKey, deadline time.Time, report func(error)) (proto.PairPollResponse, error) {
	req := proto.PairSignedRequest{PairID: pairID, Sig: ed25519.Sign(key, domain.PairSigningBytes(domain.PairingID(pairID), domain.PairActionPoll))}
	var lastErr error
	for {
		if time.Now().After(deadline) {
			if lastErr != nil {
				return proto.PairPollResponse{}, fmt.Errorf("the one-time code expired before it was confirmed (last error: %w); run the command again for a new code", lastErr)
			}
			return proto.PairPollResponse{}, errors.New("the one-time code expired before it was confirmed; run the command again for a new code")
		}
		var poll proto.PairPollResponse
		err := postJSON(ctx, apiURL(server, proto.PathPairPoll), req, &poll)
		switch {
		case err == nil && poll.Status == proto.PairConfirmed:
			return poll, nil
		case err == nil:
			if lastErr != nil {
				report(nil)
			}
			lastErr = nil
		case ctx.Err() != nil:
			return proto.PairPollResponse{}, ctx.Err()
		case !transient(err):
			return proto.PairPollResponse{}, fmt.Errorf("poll pairing: %w", err)
		default:
			if lastErr == nil {
				report(fmt.Errorf("poll pairing: %w", err))
			}
			lastErr = err
		}
		select {
		case <-ctx.Done():
			return proto.PairPollResponse{}, ctx.Err()
		case <-time.After(pollInterval):
		}
	}
}

func confirm(prompt string) bool {
	fmt.Print(prompt)
	line, _ := bufio.NewReader(stdin).ReadString('\n')
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes"
}

// httpStatusError is a non-200 reply from the server.
type httpStatusError struct {
	status int
	msg    string
}

func (e *httpStatusError) Error() string {
	if e.msg != "" {
		return fmt.Sprintf("%s (HTTP %d)", e.msg, e.status)
	}
	return fmt.Sprintf("HTTP %d", e.status)
}

// transient reports whether retrying the same request may succeed: network
// failures, server errors and rate limiting. Other statuses are answers.
func transient(err error) bool {
	var se *httpStatusError
	if errors.As(err, &se) {
		return se.status >= 500 || se.status == http.StatusTooManyRequests
	}
	var syn *json.SyntaxError
	return !errors.As(err, &syn) // a garbled 200 body is not worth retrying
}

func postJSON(ctx context.Context, url string, body, out any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &e) // best effort: a body that is not JSON leaves msg empty and the error reads "HTTP <status>"
		return &httpStatusError{status: resp.StatusCode, msg: e.Error}
	}
	return json.Unmarshal(raw, out)
}
