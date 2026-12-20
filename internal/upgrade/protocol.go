// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Package upgrade implements the console one-click upgrade.
//
// Two processes cooperate through one host directory (Dir), so the gateway
// container never needs the Docker socket:
//
//   - the gateway (unprivileged, in its container) writes an upgrade request
//     and, for offline upgrades, the uploaded package into Dir/spool;
//   - the updater (rst-ai-fabric-updater, a root systemd service on the
//     gateway host) picks the request up, re-verifies every file against the
//     embedded release keys, backs up the database, loads the new images,
//     switches the version, checks health and rolls back on failure. It
//     reports progress in Dir/status.json, which the gateway shows.
//
// The updater trusts nothing the gateway writes except the request's choice
// of action: versions must be newer than the installed one and every image or
// package must carry a valid release signature.
package upgrade

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// Request sources.
const (
	SourceOnline  = "online"  // download from the release site (signed manifest)
	SourceOffline = "offline" // the package uploaded to spool/inbox
)

// Job states.
const (
	StateRunning        = "running"
	StateSucceeded      = "succeeded"
	StateFailed         = "failed"          // failed before the switch; nothing changed
	StateRolledBack     = "rolled_back"     // failed after the switch; previous version and data restored
	StateRollbackFailed = "rollback_failed" // manual action needed
	StateInterrupted    = "interrupted"     // updater stopped mid-job (host reboot, service stop)
)

// Step keys, in execution order (rollback only on failure after the switch).
const (
	StepVerify   = "verify"
	StepDownload = "download"
	StepLoad     = "load"
	StepBackup   = "backup"
	StepSwitch   = "switch"
	StepHealth   = "health"
	StepRollback = "rollback"
)

// Step states.
const (
	StepPending = "pending"
	StepActive  = "running"
	StepDone    = "done"
	StepFailed  = "failed"
	StepSkipped = "skipped"
)

// File layout inside Dir.
const (
	StatusFile  = "status.json"
	SpoolDir    = "spool"
	RequestFile = "spool/request.json"
	InboxDir    = "spool/inbox"
	PackageFile = "spool/inbox/package.tar.gz"
	SigFile     = "spool/inbox/package.tar.gz.sig"
	UploadInfo  = "spool/inbox/package.json" // written by the gateway (display only)
	AuditedFile = "spool/audited"
)

// HeartbeatInterval is how often an idle updater rewrites status.json;
// StaleAfter is when the gateway considers it gone.
const (
	HeartbeatInterval = 5 * time.Second
	StaleAfter        = 30 * time.Second
)

// Bounds for files read from the spool.
const (
	MaxRequestSize = 4 << 10
	MaxStatusSize  = 256 << 10
	MaxPackageSize = 8 << 30
)

// VersionHeader carries the running version on /healthz so the updater can
// tell the new server from the old one.
const VersionHeader = "X-RST-Fabric-Version"

// Request asks the updater to upgrade. Written by the gateway.
type Request struct {
	ID          string    `json:"id"`
	Source      string    `json:"source"`
	Version     string    `json:"version"` // target; for offline it must match the package
	RequestedBy string    `json:"requested_by"`
	RequestedAt time.Time `json:"requested_at"`
}

// Status is status.json. Written by the updater only.
type Status struct {
	UpdaterVersion string    `json:"updater_version"`
	HeartbeatAt    time.Time `json:"heartbeat_at"`
	Job            *Job      `json:"job,omitempty"`
}

// Job is the current or last upgrade.
type Job struct {
	ID          string     `json:"id"`
	Source      string     `json:"source"`
	From        string     `json:"from"`
	To          string     `json:"to"`
	RequestedBy string     `json:"requested_by"`
	State       string     `json:"state"`
	Steps       []Step     `json:"steps"`
	Error       string     `json:"error,omitempty"`
	Backup      string     `json:"backup,omitempty"`     // backup file name under <install>/backups
	Downloaded  int64      `json:"downloaded,omitempty"` // bytes fetched from the release site
	StartedAt   time.Time  `json:"started_at"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
}

// Step is one stage of a job.
type Step struct {
	Key        string     `json:"key"`
	State      string     `json:"state"`
	Detail     string     `json:"detail,omitempty"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// Finished reports whether the job reached a final state.
func (j *Job) Finished() bool { return j != nil && j.State != StateRunning }

var (
	versionRE = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z][0-9A-Za-z.-]{0,40})?$`)
	idRE      = regexp.MustCompile(`^[0-9a-f]{16,64}$`)
)

// ValidVersion accepts plain release versions only (they become image tags
// and file names, so no build metadata or odd characters).
func ValidVersion(v string) bool { return versionRE.MatchString(v) }

// NewID returns a random job id.
func NewID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Validate checks the request shape (not whether the upgrade makes sense).
func (r *Request) Validate() error {
	if !idRE.MatchString(r.ID) {
		return errors.New("bad request id")
	}
	switch r.Source {
	case SourceOnline, SourceOffline:
	default:
		return fmt.Errorf("unknown source %q", r.Source)
	}
	if !ValidVersion(r.Version) {
		return fmt.Errorf("bad version %q", r.Version)
	}
	if len(r.RequestedBy) > 128 {
		return errors.New("requested_by too long")
	}
	return nil
}

// Dir is the shared directory (host <install>/updater, mounted into the
// gateway container).
type Dir string

// Path joins a layout constant onto the directory.
func (d Dir) Path(rel string) string { return filepath.Join(string(d), filepath.FromSlash(rel)) }

// ReadStatus reads status.json; a missing file returns (nil, nil).
func (d Dir) ReadStatus() (*Status, error) {
	b, err := readLimited(d.Path(StatusFile), MaxStatusSize)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var st Status
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, fmt.Errorf("status.json: %w", err)
	}
	return &st, nil
}

// WriteStatus atomically replaces status.json (updater side).
func (d Dir) WriteStatus(st *Status) error {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(d.Path(StatusFile), b, 0o644)
}

// WriteRequest atomically writes the request (gateway side). It fails when
// a request is already waiting.
func (d Dir) WriteRequest(r *Request) error {
	if _, err := os.Lstat(d.Path(RequestFile)); err == nil {
		return errors.New("an upgrade request is already pending")
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return WriteFileAtomic(d.Path(RequestFile), b, 0o600)
}

// PendingRequest reports whether a request is waiting for the updater.
func (d Dir) PendingRequest() bool {
	_, err := os.Lstat(d.Path(RequestFile))
	return err == nil
}

// TakeRequest reads and removes the pending request (updater side). It
// returns (nil, nil) when there is none. A malformed request is removed and
// reported as an error.
func (d Dir) TakeRequest() (*Request, error) {
	p := d.Path(RequestFile)
	fi, err := os.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer os.Remove(p)
	if !fi.Mode().IsRegular() {
		return nil, errors.New("request.json is not a regular file")
	}
	b, err := d.readSpoolFile(RequestFile, MaxRequestSize)
	if err != nil {
		return nil, err
	}
	var r Request
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("request.json: %w", err)
	}
	if err := r.Validate(); err != nil {
		return nil, err
	}
	return &r, nil
}

// Audited returns the id of the last job whose result the gateway audited.
func (d Dir) Audited() string {
	b, err := readLimited(d.Path(AuditedFile), 128)
	if err != nil {
		return ""
	}
	return string(b)
}

// SetAudited records that the gateway audited job id.
func (d Dir) SetAudited(id string) error {
	return WriteFileAtomic(d.Path(AuditedFile), []byte(id), 0o600)
}

// Fresh reports whether the updater's heartbeat is recent.
func (st *Status) Fresh(now time.Time) bool {
	return st != nil && !st.HeartbeatAt.IsZero() && now.Sub(st.HeartbeatAt) < StaleAfter
}

func readLimited(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", filepath.Base(path), limit)
	}
	return b, nil
}

// WriteFileAtomic writes via a temp file in the same directory and renames
// it over path, so readers never see a partial file.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, werr := f.Write(data)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(tmp, perm)
	}
	if werr == nil {
		werr = os.Rename(tmp, path)
	}
	if werr != nil {
		os.Remove(tmp)
	}
	return werr
}
