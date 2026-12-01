package sharing

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/vodlabs-io/recorder/internal/cloud"
)

// Uploads to the share cache. Nobody downloads from a Recorder directly: when
// someone downloads a Shared VOD this Recorder holds, the backend hands it
// upload jobs, one piece each. The Recorder reads the piece, checks it against
// its hash, and puts it in the share cache, which answers with a receipt the
// next poll hands back.

const (
	endpointWork = "/api/v1/share/work"
	// uploadSlots is how many pieces go up at once.
	uploadSlots = 2
	// workWait is how long, in seconds, the backend may hold a poll that has
	// no jobs yet; the cloud client gives up on a call after 10 s.
	workWait = 8
	// idleGap is the pause between polls that brought nothing. The backend
	// counts a Recorder that polled in the last 75 s as able to upload.
	idleGap = 15 * time.Second
	// failGap is the pause after a batch of jobs that all failed here.
	failGap = 30 * time.Second
	// errorGap is the pause after a poll that failed.
	errorGap = time.Minute
	// transferCallsPerHour keeps polls under the backend's hourly limit for
	// uploads and Downloads, apart from the share index's budget.
	transferCallsPerHour = 4000
	// maxReports is the most receipts or failures one poll carries.
	maxReports = 64
)

// DefaultUploadRate keeps uploads to 10 Mbit/s, so serving a download never
// crowds out live recordings on a home connection.
const DefaultUploadRate int64 = 10_000_000 / 8

// Why an upload job failed, as the backend reads it.
const (
	// failHash: the piece didn't match its hash (the file changed or rotted),
	// or the cache refused it for that.
	failHash = "hash_mismatch"
	// failMissing: this Recorder no longer has the file.
	failMissing = "missing"
	// failRead: the file couldn't be read now (a disk that went away).
	failRead = "read"
	// failUpload: the cache couldn't be reached, or refused the token.
	failUpload = "upload"
)

type workDone struct {
	Job     string `json:"job"`
	Receipt string `json:"receipt"`
}

type workFailed struct {
	Job    string `json:"job"`
	Reason string `json:"reason"`
}

type workRequest struct {
	Done   []workDone   `json:"done"`
	Failed []workFailed `json:"failed"`
	Max    int          `json:"max"`
	Wait   int          `json:"wait"`
}

type uploadJob struct {
	ID        string    `json:"id"`
	File      string    `json:"file"`
	Index     int64     `json:"index"`
	Offset    int64     `json:"offset"`
	Length    int64     `json:"length"`
	SHA256    string    `json:"sha256"`
	URL       string    `json:"url"`
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

type workResponse struct {
	Cache         string      `json:"cache"`
	Jobs          []uploadJob `json:"jobs"`
	UploadedToday int64       `json:"uploaded_today"`
	PollAfter     int         `json:"poll_after"`
}

// UploadStatus is the uploads part of Status.
type UploadStatus struct {
	// Cache is the backend's word on the share cache: on, off, or empty
	// before the first poll.
	Cache string `json:"cache,omitempty"`
	// Active is how many pieces are going up now.
	Active int `json:"active"`
	// UploadedToday is what the backend counted from this Recorder today
	// (UTC), in bytes.
	UploadedToday int64 `json:"uploaded_today"`
	// Pieces and Bytes count uploads since the Recorder started.
	Pieces    int64     `json:"pieces"`
	Bytes     int64     `json:"bytes"`
	LastAt    time.Time `json:"last_at,omitzero"`
	LastError string    `json:"last_error,omitempty"`
	// Rate is the upload limit, in bytes a second.
	Rate int64 `json:"rate"`
}

// uploads is the uploader's state, under Service.mu.
type uploads struct {
	status UploadStatus
	calls  []time.Time // polls in the last hour
}

type uploadResult struct {
	job     uploadJob
	receipt string
	reason  string // empty on success
	err     error
}

// uploadsWanted says whether to poll for jobs: Sharing is on and linked, the
// backend takes this Recorder's shares, and it holds at least one of them.
func (s *Service) uploadsWanted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.settings.Enabled || s.account == nil || !s.account.Linked() || s.blocked != "" || !s.st.Active {
		return false
	}
	return len(s.st.heldIDs()) > 0
}

// runUploads polls for upload jobs and runs them, until ctx ends.
func (s *Service) runUploads(ctx context.Context) {
	results := make(chan uploadResult, uploadSlots)
	var done []workDone
	var failed []workFailed
	active := 0
	next := s.now()
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	collect := func(r uploadResult) {
		active--
		s.noteUpload(r, active)
		switch {
		case r.reason == "":
			done = append(done, workDone{Job: r.job.ID, Receipt: r.receipt})
		default:
			failed = append(failed, workFailed{Job: r.job.ID, Reason: r.reason})
		}
	}
	for {
		// Take every result that is in.
		for drained := false; !drained; {
			select {
			case r := <-results:
				collect(r)
			default:
				drained = true
			}
		}
		reports := len(done) + len(failed)
		wanted := s.uploadsWanted()
		free := uploadSlots - active
		// Poll now when there are receipts to hand back, or when a slot is
		// free and the pause is over.
		due := reports > 0 || (wanted && free > 0 && !s.now().Before(next))
		if !due {
			wait := time.Minute
			if wanted && free > 0 {
				wait = max(next.Sub(s.now()), 0)
			}
			timer.Reset(wait)
			select {
			case <-ctx.Done():
				return
			case r := <-results:
				collect(r)
			case <-s.uploadPoke:
				// Something changed: look now rather than after the pause.
				next = s.now()
			case <-timer.C:
			}
			timer.Stop()
			continue
		}
		take := 0
		if wanted {
			take = free
		}
		wait := 0
		if take > 0 && active == 0 && reports == 0 {
			wait = workWait
		}
		sendDone, sendFailed := done[:min(len(done), maxReports)], failed[:min(len(failed), maxReports)]
		resp, err := s.pollWork(ctx, workRequest{Done: sendDone, Failed: sendFailed, Max: take, Wait: wait})
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			if !errors.Is(err, errRateLimited) {
				s.log.Debug("Share cache poll failed", "error", err)
			}
			s.setUploadError(err)
			next = s.now().Add(errorGap)
			var apiErr *cloud.APIError
			if errors.As(err, &apiErr) && apiErr.Status >= 400 && apiErr.Status < 500 {
				// Refused for good (not linked, not in the alpha, a bad
				// body): the receipts can't be handed back.
				done, failed = nil, nil
			} else if reports > 0 {
				// Keep the receipts for the next poll, but don't spin on them.
				s.sleep(ctx, errorGap)
			}
			continue
		}
		done, failed = done[len(sendDone):], failed[len(sendFailed):]
		s.noteWork(resp)
		gap := idleGap
		if resp.PollAfter > 0 {
			gap = time.Duration(resp.PollAfter) * time.Second
		}
		started := 0
		for _, j := range resp.Jobs {
			if active >= uploadSlots {
				// More than was asked for: hand it back.
				failed = append(failed, workFailed{Job: j.ID, Reason: failUpload})
				continue
			}
			active++
			started++
			s.setActive(active)
			go func(j uploadJob) { results <- s.uploadPiece(ctx, j) }(j)
		}
		switch {
		case resp.Cache != "on":
			next = s.now().Add(max(gap, 10*time.Minute))
		case started == 0:
			next = s.now().Add(gap)
		default:
			next = s.now()
		}
	}
}

// pollWork sends one poll.
func (s *Service) pollWork(ctx context.Context, req workRequest) (workResponse, error) {
	var resp workResponse
	if req.Done == nil {
		req.Done = []workDone{}
	}
	if req.Failed == nil {
		req.Failed = []workFailed{}
	}
	body, err := json.Marshal(req)
	if err != nil {
		return resp, err
	}
	if err := s.spendTransfer(); err != nil {
		return resp, err
	}
	err = s.cloud.DoSigned(ctx, http.MethodPost, endpointWork, "application/json", body, &resp)
	var apiErr *cloud.APIError
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusServiceUnavailable && apiErr.Code == "cache_off" {
		return workResponse{Cache: "off", PollAfter: 600}, nil
	}
	return resp, s.classify(err)
}

func (s *Service) spendTransfer() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if now.Before(s.backoff) {
		return errRateLimited
	}
	cut := 0
	for cut < len(s.up.calls) && now.Sub(s.up.calls[cut]) > time.Hour {
		cut++
	}
	s.up.calls = s.up.calls[cut:]
	if len(s.up.calls) >= transferCallsPerHour {
		return errRateLimited
	}
	s.up.calls = append(s.up.calls, now)
	return nil
}

func (s *Service) sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// fileBySHA finds a hashed file of this Recorder's that is still as it was.
func (s *Service) fileBySHA(sha string) (string, fileEntry, bool) {
	s.mu.Lock()
	var paths []string
	for p, fe := range s.st.Files {
		if fe.SHA256 == sha {
			paths = append(paths, p)
		}
	}
	s.mu.Unlock()
	for _, p := range paths {
		if fe, ok := s.cachedFile(p); ok {
			return p, fe, true
		}
	}
	return "", fileEntry{}, false
}

// uploadPiece reads one piece, checks it, and puts it in the share cache.
func (s *Service) uploadPiece(ctx context.Context, j uploadJob) uploadResult {
	res := uploadResult{job: j}
	if !j.ExpiresAt.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, j.ExpiresAt)
		defer cancel()
	}
	path, fe, ok := s.fileBySHA(j.File)
	if !ok {
		res.reason = failMissing
		return res
	}
	if !ValidHash(j.SHA256) || j.Length <= 0 || j.Length > fe.PieceSize || j.Offset != j.Index*fe.PieceSize ||
		j.Offset+j.Length > fe.Size || CheckCacheURL(j.URL) != nil {
		res.reason, res.err = failUpload, errors.New("the job doesn't fit the file")
		return res
	}
	data, err := readPiece(path, j.Offset, j.Length)
	if err != nil {
		res.reason, res.err = failRead, err
		return res
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != j.SHA256 {
		// The file changed or rotted: hash it again on the next pass.
		s.mu.Lock()
		delete(s.st.Files, path)
		_ = s.saveLocked()
		s.mu.Unlock()
		res.reason, res.err = failHash, errors.New("a piece no longer matches its hash")
		return res
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, j.URL,
		s.upLimit.Reader(ctx, bytes.NewReader(data)))
	if err != nil {
		res.reason, res.err = failUpload, err
		return res
	}
	req.ContentLength = int64(len(data))
	req.Header.Set("Authorization", "Bearer "+j.Token)
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := s.transfer.Do(req)
	if err != nil {
		res.reason, res.err = failUpload, err
		return res
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	switch {
	case resp.StatusCode == http.StatusOK:
		var out struct {
			Receipt string `json:"receipt"`
		}
		if json.Unmarshal(body, &out) != nil || out.Receipt == "" {
			res.reason, res.err = failUpload, errors.New("the share cache sent no receipt")
			return res
		}
		res.receipt = out.Receipt
	case resp.StatusCode == http.StatusUnprocessableEntity:
		res.reason, res.err = failHash, errors.New("the share cache refused a piece as not matching its hash")
	default:
		code := errorCode(body)
		if code == "" {
			code = http.StatusText(resp.StatusCode)
		}
		res.reason, res.err = failUpload, fmt.Errorf("the share cache answered %d (%s)", resp.StatusCode, code)
	}
	return res
}

func readPiece(path string, offset, length int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data := make([]byte, length)
	if _, err := f.ReadAt(data, offset); err != nil {
		return nil, err
	}
	return data, nil
}

func (s *Service) noteUpload(r uploadResult, active int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.up.status.Active = active
	if r.reason == "" {
		s.up.status.Pieces++
		s.up.status.Bytes += r.job.Length
		s.up.status.LastAt = s.now()
		s.up.status.LastError = ""
		return
	}
	if r.err != nil {
		s.up.status.LastError = r.err.Error()
	}
	if r.reason == failHash {
		s.log.Warn("A shared piece didn't match its hash; the file will be hashed again", "error", r.err)
	}
}

func (s *Service) noteWork(resp workResponse) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.up.status.Cache = resp.Cache
	s.up.status.UploadedToday = resp.UploadedToday
}

func (s *Service) setActive(n int) {
	s.mu.Lock()
	s.up.status.Active = n
	s.mu.Unlock()
}

func (s *Service) setUploadError(err error) {
	if errors.Is(err, errRateLimited) {
		return
	}
	s.mu.Lock()
	s.up.status.LastError = err.Error()
	s.mu.Unlock()
}

// SetUploadRate sets how fast pieces go up to the share cache, in bytes a
// second; 0 is the default.
func (s *Service) SetUploadRate(bytesPerSecond int64) error {
	if bytesPerSecond < 0 {
		return errors.New("the rate can't be negative")
	}
	if err := s.updateSettings(func(st *Settings) error { st.UploadRate = bytesPerSecond; return nil }); err != nil {
		return err
	}
	s.upLimit.SetRate(s.Settings().uploadRate())
	return nil
}

// pokeUploads wakes the uploader, after Sharing or the link changed.
func (s *Service) pokeUploads() {
	select {
	case s.uploadPoke <- struct{}{}:
	default:
	}
}
