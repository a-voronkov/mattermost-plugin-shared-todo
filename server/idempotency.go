package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
)

const (
	idempotencyHeader      = "Idempotency-Key"
	idempotencyReplayed    = "Idempotent-Replayed"
	idempotencyKeyPrefix   = "idem_"
	maxIdempotencyKeyRunes = 255

	// idempotencyTTLSeconds is how long a recorded response is replayed.
	idempotencyTTLSeconds = 24 * 60 * 60
	// idempotencyLeaseMillis is how long a claimed key counts as "in progress"; a request that
	// did not finish by then (the server died) may be taken over by a retry. It is far longer
	// than any request should take, because a request that outlives it can run twice; the cost
	// is that a retry after a crash waits this long.
	idempotencyLeaseMillis = 5 * 60 * 1000
	// idempotencyFinishAttempts is how often recording a finished response is tried.
	idempotencyFinishAttempts = 3

	idemPending = "pending"
	idemDone    = "done"
)

// idemRecord is the stored state of one idempotency key.
type idemRecord struct {
	State       string `json:"state"`
	Fingerprint string `json:"fingerprint"`
	// LeaseUntil: while pending, the time (ms) until which the claiming request owns the key.
	LeaseUntil int64  `json:"lease_until,omitempty"`
	Status     int    `json:"status,omitempty"`
	Body       []byte `json:"body,omitempty"`
}

// idempotency implements the Idempotency-Key header of writing requests: a retry with the same
// key and body gets the recorded response instead of running the request again.
type idempotency struct {
	api MattermostAPI
	now func() int64
}

// idemOutcome is what claim found.
type idemOutcome int

const (
	idemClaimed  idemOutcome = iota // the key is ours: run the request
	idemReplay                      // a finished request with the same body: replay it
	idemReused                      // the key belongs to a different request
	idemInFlight                    // the same request is still running
)

func hash(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		_, _ = io.WriteString(h, p)
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (i *idempotency) set(key string, old []byte, record *idemRecord) (bool, []byte, error) {
	value, err := json.Marshal(record)
	if err != nil {
		return false, nil, errors.Wrap(err, "failed to encode an idempotency record")
	}
	ok, appErr := i.api.KVSetWithOptions(key, value, model.PluginKVSetOptions{
		Atomic:          true,
		OldValue:        old,
		ExpireInSeconds: idempotencyTTLSeconds,
	})
	if appErr != nil {
		return false, nil, errors.Wrap(appErr, "failed to save an idempotency record")
	}
	return ok, value, nil
}

// claim takes the key for a request with the given body fingerprint, or reports why not.
// claimed is the stored value of our claim, needed to finish or release it.
func (i *idempotency) claim(key, fingerprint string) (outcome idemOutcome, found *idemRecord, claimed []byte, err error) {
	for attempt := 0; attempt < storeRetries; attempt++ {
		contentionPause(attempt)
		raw, appErr := i.api.KVGet(key)
		if appErr != nil {
			return 0, nil, nil, errors.Wrap(appErr, "failed to load an idempotency record")
		}
		pending := &idemRecord{State: idemPending, Fingerprint: fingerprint, LeaseUntil: i.now() + idempotencyLeaseMillis}
		if raw != nil {
			record := &idemRecord{}
			if jerr := json.Unmarshal(raw, record); jerr != nil {
				return 0, nil, nil, errors.Wrap(jerr, "failed to decode an idempotency record")
			}
			switch {
			case record.State == idemPending && record.LeaseUntil <= i.now():
				// A pending claim whose request died: take it over, whatever request it was,
				// since nothing was recorded for it.
			case record.Fingerprint != fingerprint:
				return idemReused, record, nil, nil
			case record.State == idemDone:
				return idemReplay, record, nil, nil
			default:
				return idemInFlight, record, nil, nil
			}
		}
		ok, value, serr := i.set(key, raw, pending)
		if serr != nil {
			return 0, nil, nil, serr
		}
		if ok {
			return idemClaimed, nil, value, nil
		}
	}
	return 0, nil, nil, errStoreContention
}

// recorder captures a handler's response so it can be both sent and stored.
type recorder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *recorder) Header() http.Header         { return r.header }
func (r *recorder) Write(b []byte) (int, error) { return r.body.Write(b) }
func (r *recorder) WriteHeader(status int)      { r.status = status }

// succeeded reports whether a response means the request was carried out. Only those are
// recorded: every error is answered before anything is stored, so a retry may run again, and an
// error that goes away (the caller was added to the channel, a lookup failed) must not stick.
func succeeded(status int) bool {
	return status >= http.StatusOK && status < http.StatusMultipleChoices
}

// finish records the response of a request that claimed key. A failure to record leaves the
// claim pending, so a retry after the lease would run the request a second time: logged as an
// error, as is losing the claim to a takeover (the request outlived its lease).
func (h *httpAPI) finish(r *http.Request, key string, claimed []byte, done *idemRecord) {
	for attempt := 1; ; attempt++ {
		ok, _, err := h.idem.set(key, claimed, done)
		switch {
		case err == nil && ok:
			return
		case err == nil:
			h.api.LogError("An idempotent request outlived its lease and was taken over; it may have run twice", "path", r.URL.Path)
			return
		case attempt == idempotencyFinishAttempts:
			h.api.LogError("Failed to record the response of an idempotent request; a retry after the lease will run it again", "path", r.URL.Path, "err", err.Error())
			return
		}
	}
}

// release gives up a claim, so that a retry runs the request.
func (h *httpAPI) release(r *http.Request, key string, claimed []byte) {
	if _, appErr := h.api.KVCompareAndDelete(key, claimed); appErr != nil {
		h.api.LogError("Failed to release an idempotency key; retries wait for its lease", "path", r.URL.Path, "err", appErr.Error())
	}
}

// withIdempotency wraps writing handlers. Requests without the header pass through.
func (h *httpAPI) withIdempotency(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		idemKey := r.Header.Get(idempotencyHeader)
		if idemKey == "" || r.Method == http.MethodGet || r.Method == http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		if len([]rune(idemKey)) > maxIdempotencyKeyRunes {
			writeError(w, http.StatusBadRequest, "the Idempotency-Key header is too long")
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBody))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))

		key := idempotencyKeyPrefix + hash(userID(r), r.Method, r.URL.Path, idemKey)[:40]
		fingerprint := hash(r.URL.RawQuery, string(body))
		outcome, found, claimed, err := h.idem.claim(key, fingerprint)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		switch outcome {
		case idemReused:
			h.writeAPIError(w, &apiError{Status: http.StatusUnprocessableEntity, Code: codeIdempotencyKeyReused, Operation: -1,
				Message: "this Idempotency-Key was used for a different request"})
			return
		case idemInFlight:
			h.writeAPIError(w, &apiError{Status: http.StatusConflict, Code: codeInProgress, Operation: -1,
				Message: "a request with this Idempotency-Key is still running; retry later"})
			return
		case idemReplay:
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set(idempotencyReplayed, "true")
			w.WriteHeader(found.Status)
			_, _ = w.Write(found.Body)
			return
		}

		rec := &recorder{header: http.Header{}, status: http.StatusOK}
		func() {
			// A panic must not leave the key claimed: retries would wait for the lease and then
			// be refused as "reused" if their body differs. withRecovery answers the request.
			defer func() {
				if p := recover(); p != nil {
					h.release(r, key, claimed)
					panic(p)
				}
			}()
			next.ServeHTTP(rec, r)
		}()
		for k, v := range rec.header {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.status)
		_, _ = w.Write(rec.body.Bytes())

		if succeeded(rec.status) {
			h.finish(r, key, claimed, &idemRecord{State: idemDone, Fingerprint: fingerprint, Status: rec.status, Body: rec.body.Bytes()})
			return
		}
		h.release(r, key, claimed)
	})
}
