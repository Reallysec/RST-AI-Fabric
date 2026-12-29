// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/release"
	"github.com/reallysec/rst-ai-fabric/internal/store"
	"github.com/reallysec/rst-ai-fabric/internal/upgrade"
)

// uploadInfo describes the offline package waiting in the spool
// (informational; the updater re-verifies the package itself).
type uploadInfo struct {
	Version    string    `json:"version"`
	Arch       string    `json:"arch"`
	Size       int64     `json:"size"`
	UploadedAt time.Time `json:"uploaded_at"`
	UploadedBy string    `json:"uploaded_by"`
	// Notes are the release notes from the package, for the versions after
	// the running one. Kept in the spool file; the console gets Versions.
	Notes    []release.VersionNotes `json:"release_notes,omitempty"`
	Versions []release.NotesView    `json:"versions,omitempty"`
}

// upgradeState backs the one-click upgrade endpoints.
type upgradeState struct {
	uploadMu sync.Mutex // one upload at a time
	startMu  sync.Mutex // serializes start requests
	history  sync.Mutex // guards the stored upgrade history
}

type upgradeResponse struct {
	Configured bool             `json:"configured"`
	Updater    *updaterInfo     `json:"updater"`
	Job        *upgrade.Job     `json:"job"`
	Pending    bool             `json:"pending"`
	Upload     *uploadInfo      `json:"upload"`
	Current    string           `json:"current"`
	Online     *onlineCandidate `json:"online"`
	// HA: one-click upgrade is off because an active/standby pair is upgraded
	// by hand, host by host.
	HA bool `json:"ha,omitempty"`
}

type updaterInfo struct {
	Available   bool      `json:"available"`
	Version     string    `json:"version"`
	HeartbeatAt time.Time `json:"heartbeat_at"`
}

// onlineCandidate is the verified release the gateway may upgrade to online.
type onlineCandidate struct {
	Version string `json:"version"`
	Direct  bool   `json:"direct"`
}

func (s *Server) upgradeVerifier() *release.Verifier {
	if s.UpgradeVerifier != nil {
		return s.UpgradeVerifier
	}
	return release.DefaultVerifier()
}

func (s *Server) upgradeSnapshot() (upgradeResponse, *upgrade.Status) {
	resp := upgradeResponse{Configured: s.UpgradeDir != "", Current: s.System.Version}
	if s.Updates != nil {
		if st := s.Updates.Status(); st.UpdateAvailable && st.Latest != "" {
			resp.Online = &onlineCandidate{Version: st.Latest, Direct: st.DirectUpgrade}
		}
	}
	if s.Pair != nil {
		resp.Configured, resp.HA = false, true
	}
	if s.UpgradeDir == "" || s.Pair != nil {
		return resp, nil
	}
	d := s.UpgradeDir
	st, err := d.ReadStatus()
	if err != nil {
		slog.Warn("upgrade status unreadable", "err", err)
	}
	if st != nil {
		resp.Updater = &updaterInfo{Available: st.Fresh(time.Now()), Version: st.UpdaterVersion, HeartbeatAt: st.HeartbeatAt}
		resp.Job = st.Job
	}
	resp.Pending = d.PendingRequest()
	if b, err := os.ReadFile(d.Path(upgrade.UploadInfo)); err == nil {
		var u uploadInfo
		if json.Unmarshal(b, &u) == nil {
			if _, err := os.Stat(d.Path(upgrade.PackageFile)); err == nil {
				resp.Upload = &u
			}
		}
	}
	return resp, st
}

// getUpgrade: GET /api/system/upgrade.
func (s *Server) getUpgrade(w http.ResponseWriter, r *http.Request) {
	resp, _ := s.upgradeSnapshot()
	w.Header().Set("Cache-Control", "no-store")
	writeUpgrade(w, http.StatusOK, resp)
}

// writeUpgrade answers with the notes of an uploaded package in the caller's language.
func writeUpgrade(w http.ResponseWriter, status int, resp upgradeResponse) {
	if u := resp.Upload; u != nil {
		u.Versions, u.Notes = release.NotesViews(release.NotesBetween(u.Notes, resp.Current, u.Version), isEnglish(w)), nil
	}
	writeJSON(w, status, resp)
}

// upgradeReady checks the preconditions shared by upload and start.
func (s *Server) upgradeReady(w http.ResponseWriter, r *http.Request) (*upgradeResponse, bool) {
	if s.UpgradeDir == "" {
		writeError(w, http.StatusConflict, "upgrade_unavailable", "未配置一键升级（RST_FABRIC_UPDATER_DIR）")
		return nil, false
	}
	// The updater stops one gateway, backs up and, on failure, restores the
	// whole database: not safe while the other gateway takes over and writes.
	if s.Pair != nil {
		writeError(w, http.StatusConflict, "ha_manual_upgrade", "主备部署不支持一键升级，请按《部署运维手册》逐台升级")
		return nil, false
	}
	// Upgrades are interactive admin actions: no API tokens.
	if currentSessionHash(r) == "" {
		writeError(w, http.StatusForbidden, "session_required", "升级只能在控制台登录后操作，不接受 API 令牌")
		return nil, false
	}
	resp, _ := s.upgradeSnapshot()
	if resp.Updater == nil || !resp.Updater.Available {
		writeError(w, http.StatusConflict, "updater_unavailable", "升级助手未安装或未运行，请按《部署运维手册》安装 rst-ai-fabric-updater 服务")
		return nil, false
	}
	if resp.Pending || (resp.Job != nil && !resp.Job.Finished()) {
		writeError(w, http.StatusConflict, "upgrade_running", "已有升级任务在进行中")
		return nil, false
	}
	return &resp, true
}

type startUpgradeRequest struct {
	Source  string `json:"source"`
	Version string `json:"version"`
}

// startUpgrade: POST /api/system/upgrade.
func (s *Server) startUpgrade(w http.ResponseWriter, r *http.Request) {
	var in startUpgradeRequest
	if !decode(w, r, &in) {
		return
	}
	s.upgrade.startMu.Lock()
	defer s.upgrade.startMu.Unlock()
	resp, ok := s.upgradeReady(w, r)
	if !ok {
		return
	}
	switch in.Source {
	case upgrade.SourceOnline:
		// The cached check can be up to a day old. When a newer release came
		// out since, the updater (which fetches the manifest itself) would
		// refuse the stale version, so refresh first and let the admin see
		// the newer release and its notes before upgrading.
		if s.Updates != nil && s.Updates.Enabled() {
			s.Updates.ForceCheck(r.Context())
			if snap, _ := s.upgradeSnapshot(); snap.Online != nil {
				resp.Online = snap.Online
			}
		}
		if resp.Online != nil && resp.Online.Version != in.Version && release.Newer(resp.Online.Version, in.Version) {
			writeError(w, http.StatusConflict, "update_changed", "发布站已有更新的版本，请查看新版本的更新说明后再升级")
			return
		}
		if resp.Online == nil || resp.Online.Version != in.Version {
			writeError(w, http.StatusConflict, "no_online_update", "没有可在线升级的新版本，请先检查更新")
			return
		}
		if !resp.Online.Direct {
			writeError(w, http.StatusConflict, "not_direct", "当前版本不能直接升级到该版本")
			return
		}
	case upgrade.SourceOffline:
		if resp.Upload == nil || resp.Upload.Version != in.Version {
			writeError(w, http.StatusConflict, "no_package", "请先上传离线升级包")
			return
		}
	default:
		writeError(w, http.StatusBadRequest, "bad_request", "source 必须是 online 或 offline")
		return
	}
	if !release.Newer(in.Version, s.System.Version) || !upgrade.ValidVersion(in.Version) {
		writeError(w, http.StatusConflict, "not_newer", "只能升级到比当前更新的版本")
		return
	}
	u := currentUser(r)
	req := &upgrade.Request{
		ID: upgrade.NewID(), Source: in.Source, Version: in.Version,
		RequestedBy: u.Username, RequestedAt: time.Now().UTC(),
	}
	// Recorded first, so that the record is in the database backup and
	// survives a rollback.
	s.recordUpgradeStart(r.Context(), req, resp)
	if err := s.UpgradeDir.WriteRequest(req); err != nil {
		s.dropUpgradeRecord(r.Context(), req.ID)
		internalError(w, err)
		return
	}
	s.audit(r, "system.upgrade_start", "system", "upgrade", map[string]any{
		"id": req.ID, "source": req.Source, "from": s.System.Version, "to": req.Version,
	})
	out, _ := s.upgradeSnapshot()
	writeUpgrade(w, http.StatusAccepted, out)
}

// uploadUpgradePackage: POST /api/system/upgrade/package, multipart with
// parts "package" (the offline .tar.gz) and "signature" (its .sig). The
// signature, version and architecture are checked before the package is
// handed to the updater, which verifies it again.
func (s *Server) uploadUpgradePackage(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		writeError(w, http.StatusUnsupportedMediaType, "bad_content_type", "Content-Type 必须为 multipart/form-data")
		return
	}
	if !s.upgrade.uploadMu.TryLock() {
		writeError(w, http.StatusConflict, "upload_running", "已有升级包正在上传")
		return
	}
	defer s.upgrade.uploadMu.Unlock()
	if _, ok := s.upgradeReady(w, r); !ok {
		return
	}
	d := s.UpgradeDir
	r.Body = http.MaxBytesReader(w, r.Body, upgrade.MaxPackageSize+(1<<20))
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "请求体不是合法的 multipart")
		return
	}
	tmp, err := os.CreateTemp(d.Path(upgrade.InboxDir), ".upload-*")
	if err != nil {
		internalError(w, err)
		return
	}
	tmpName := tmp.Name()
	keep := false
	defer func() {
		tmp.Close()
		if !keep {
			os.Remove(tmpName)
		}
	}()
	var sig, digest []byte
	var size int64
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "上传中断或超过大小限制")
			return
		}
		switch part.FormName() {
		case "signature":
			sig, err = io.ReadAll(io.LimitReader(part, release.MaxSignatureSize+1))
			if err != nil || len(sig) > release.MaxSignatureSize {
				writeError(w, http.StatusBadRequest, "bad_signature", "签名文件无效")
				return
			}
		case "package":
			h := sha256.New()
			size, err = io.Copy(io.MultiWriter(tmp, h), part)
			if err != nil {
				writeError(w, http.StatusBadRequest, "bad_request", "上传中断或超过大小限制")
				return
			}
			digest = h.Sum(nil)
		}
		part.Close()
	}
	if digest == nil || sig == nil {
		writeError(w, http.StatusBadRequest, "bad_request", "需要同时上传升级包（.tar.gz）和签名文件（.tar.gz.sig）")
		return
	}
	if !stillSignedIn(w, r) {
		return
	}
	if err := tmp.Close(); err != nil {
		internalError(w, err)
		return
	}
	if err := s.upgradeVerifier().VerifyDigest(release.PurposeFile, digest, sig); err != nil {
		writeError(w, http.StatusBadRequest, "signature_invalid", "升级包签名校验失败：文件不完整、被修改，或不是官方发布的升级包")
		return
	}
	info, err := upgrade.ScanPackage(tmpName, nil)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_package", "不是有效的 RST AI Fabric 离线升级包")
		return
	}
	if info.Arch != runtime.GOARCH {
		writeError(w, http.StatusBadRequest, "wrong_arch", "升级包架构与本机不一致")
		return
	}
	if !release.Newer(info.Version, s.System.Version) {
		writeError(w, http.StatusConflict, "not_newer", "只能升级到比当前更新的版本")
		return
	}
	if err := os.Rename(tmpName, d.Path(upgrade.PackageFile)); err != nil {
		internalError(w, err)
		return
	}
	keep = true
	if err := upgrade.WriteFileAtomic(d.Path(upgrade.SigFile), sig, 0o600); err != nil {
		internalError(w, err)
		return
	}
	u := currentUser(r)
	meta, _ := json.Marshal(uploadInfo{Version: info.Version, Arch: info.Arch, Size: size, UploadedAt: time.Now().UTC(), UploadedBy: u.Username,
		Notes: release.NotesBetween(info.Notes, s.System.Version, info.Version)})
	if err := upgrade.WriteFileAtomic(d.Path(upgrade.UploadInfo), meta, 0o600); err != nil {
		internalError(w, err)
		return
	}
	s.audit(r, "system.upgrade_upload", "system", "upgrade", map[string]any{"version": info.Version, "size": size})
	out, _ := s.upgradeSnapshot()
	writeUpgrade(w, http.StatusOK, out)
}

// deleteUpgradePackage: DELETE /api/system/upgrade/package.
func (s *Server) deleteUpgradePackage(w http.ResponseWriter, r *http.Request) {
	if s.UpgradeDir == "" {
		writeError(w, http.StatusConflict, "upgrade_unavailable", "未配置一键升级（RST_FABRIC_UPDATER_DIR）")
		return
	}
	resp, _ := s.upgradeSnapshot()
	if resp.Pending || (resp.Job != nil && !resp.Job.Finished()) {
		writeError(w, http.StatusConflict, "upgrade_running", "已有升级任务在进行中")
		return
	}
	for _, p := range []string{upgrade.PackageFile, upgrade.SigFile, upgrade.UploadInfo} {
		os.Remove(s.UpgradeDir.Path(p))
	}
	w.WriteHeader(http.StatusNoContent)
}

// RunUpgradeAudit records each finished upgrade job in the audit log once
// (the updater has no database access) and keeps the upgrade history
// current. Typically the new version audits its own upgrade right after
// starting.
func (s *Server) RunUpgradeAudit(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if s.UpgradeDir != "" {
			s.auditUpgradeResult(ctx)
		}
		if _, err := s.syncUpgradeHistory(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("upgrade history", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Server) auditUpgradeResult(ctx context.Context) {
	d := s.UpgradeDir
	st, err := d.ReadStatus()
	if err != nil || st == nil || st.Job == nil || !st.Job.Finished() || d.Audited() == st.Job.ID {
		return
	}
	j := st.Job
	detail, _ := json.Marshal(map[string]any{
		"id": j.ID, "source": j.Source, "from": j.From, "to": j.To, "state": j.State, "error": j.Error, "backup": j.Backup,
	})
	a := &store.Audit{Action: "system.upgrade_result", TargetType: "system", TargetID: "upgrade", Username: j.RequestedBy, Detail: detail}
	if s.Store != nil {
		actx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err = s.Store.InsertAudit(actx, a)
		cancel()
		if err != nil {
			slog.Error("audit upgrade result", "err", err)
			return
		}
	}
	if err := d.SetAudited(j.ID); err != nil {
		slog.Warn("record audited upgrade", "err", err)
	}
}
