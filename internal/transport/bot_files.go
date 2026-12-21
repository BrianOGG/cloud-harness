package transport

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/tools"
)

// Keep pairing state and delivery snapshots out of repositories and DB backups.
func privateDirectory(kind, id string) (string, error) {
	root, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, "cloud-harness", security.ControlDir, "private", kind, jobKey(kind, id))
	return dir, os.MkdirAll(dir, 0700)
}

func DeviceDirectory(dbPath string) (string, error) {
	return privateDirectory("devices", canonicalWorkspacePath(dbPath))
}

func botDirectory(service string) (string, error) {
	if service == "" {
		return "", domain.E(domain.CodeConflict, "设备身份不可用")
	}
	return privateDirectory("bot", service)
}

func peerCipher(service string, create bool) (cipher.AEAD, error) {
	dir, err := botDirectory(service)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "peer.credential.key")
	key, err := os.ReadFile(path)
	if os.IsNotExist(err) && create {
		key = make([]byte, 32)
		if _, err = rand.Read(key); err != nil {
			return nil, err
		}
		f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return nil, e
		}
		_, err = f.Write(key)
		if e = f.Close(); err == nil {
			err = e
		}
	}
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (p *botPeer) sealToken(service, token string) error {
	aead, err := peerCipher(service, true)
	if err != nil {
		return err
	}
	p.Credential = aead.Seal(nil, nil, []byte(token), []byte(p.ID+"\x00"+p.URL))
	return nil
}

func (p botPeer) token(service string) (string, error) {
	aead, err := peerCipher(service, false)
	if err == nil {
		data, err := aead.Open(nil, nil, p.Credential, []byte(p.ID+"\x00"+p.URL))
		if err == nil {
			return string(data), nil
		}
	}
	return "", domain.E(domain.CodeAuthDenied, "请重新配对执行机")
}

func (s *Server) publishFile(ctx context.Context, item *storage.BotEntry, path string) error {
	run, err := s.Manager.Store.GetRun(ctx, item.RunID)
	if err != nil {
		return err
	}
	root := s.workspaceForRun(run)
	policy, err := security.LoadPolicy(root)
	if err != nil {
		return err
	}
	if tools.SensitivePath(path) || tools.CheckProjectFile(policy, path) != nil {
		return domain.E(domain.CodeAuthDenied, "无法交付该工作区文件")
	}
	source, err := tools.OpenProjectFile(root, path)
	if err != nil {
		return err
	}
	defer func() { _ = source.Close() }()
	info, err := source.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return domain.E(domain.CodeInvalidArgument, "请选择普通文件")
	}
	dir, err := botDirectory(s.ServiceID())
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, "publish-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temp.Name()) }()
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(temp, hash), source)
	closeErr := temp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	after, err := source.Stat()
	if err != nil || n != info.Size() || after.Size() != n || !after.ModTime().Equal(info.ModTime()) {
		return domain.E(domain.CodeConflict, "文件已变化，请重新交付")
	}
	item.Digest = hex.EncodeToString(hash.Sum(nil))
	item.File = &storage.BotFile{Name: filepath.Base(path), Size: n, State: "ready"}
	return os.Rename(temp.Name(), filepath.Join(dir, item.Digest))
}

func (s *Server) botFile(w http.ResponseWriter, r *http.Request) {
	item, err := s.Manager.Store.BotEntry(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if r.Method == http.MethodPost {
		if err := s.requestFile(r.Context(), item); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	s.serveBotFile(w, r, item)
}

func (s *Server) requestFile(ctx context.Context, item storage.BotEntry) error {
	if _, busy := s.bot.workers.LoadOrStore(item.ID, true); busy {
		return nil
	}
	defer s.bot.workers.Delete(item.ID)
	item, err := s.Manager.Store.BotEntry(ctx, item.ID)
	if err != nil {
		return err
	}
	if item.File == nil {
		return domain.E(domain.CodeNotFound, "找不到文件")
	}
	if item.File.State == "ready" || item.File.State == "transferring" {
		return nil
	}
	if item.Job == nil {
		return domain.E(domain.CodeConflict, "文件已不可用")
	}
	item.File.State = "transferring"
	return s.Manager.Store.SaveBotEntry(ctx, item)
}

func (s *Server) delegationFile(w http.ResponseWriter, r *http.Request) {
	key, err := s.delegationKey(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	item, err := s.Manager.Store.BotEntry(r.Context(), r.PathValue("file"))
	if err != nil || item.RunID != "run_"+key {
		writeErr(w, domain.E(domain.CodeNotFound, "找不到委派文件"))
		return
	}
	s.serveBotFile(w, r, item)
}

func (s *Server) serveBotFile(w http.ResponseWriter, r *http.Request, item storage.BotEntry) {
	if item.File == nil || item.File.State != "ready" || !validDigest(item.Digest) {
		writeErr(w, domain.E(domain.CodeConflict, "文件尚未就绪"))
		return
	}
	dir, err := botDirectory(s.ServiceID())
	if err != nil {
		writeErr(w, err)
		return
	}
	file, err := os.OpenInRoot(dir, item.Digest)
	if err != nil {
		writeErr(w, domain.E(domain.CodeNotFound, "已交付的文件不存在"))
		return
	}
	defer func() { _ = file.Close() }()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", attachmentContentDisposition(item.File.Name))
	http.ServeContent(w, r, item.File.Name, item.CreatedAt, file)
}

func validDigest(value string) bool {
	_, err := hex.DecodeString(value)
	return len(value) == 64 && err == nil
}

func (s *Server) receiveFileCard(ctx context.Context, cfg botConfig, task storage.BotEntry, file jobFile) error {
	if !validDigest(file.Digest) || file.Size < 0 || !filepath.IsLocal(file.ID) || file.ID == "." || file.Name == "" || file.Name == "." || file.Name == ".." || strings.ContainsAny(file.Name+file.ID, "/\\\r\n\x00") {
		return domain.E(domain.CodeInvalidArgument, "远程文件信息无效")
	}
	id := "file_" + jobKey(task.ID, file.ID)
	if _, err := s.Manager.Store.BotEntry(ctx, id); err == nil {
		return nil
	} else if !domain.IsCode(err, domain.CodeNotFound) {
		return err
	}
	item := storage.BotEntry{BotMessage: storage.BotMessage{ID: id, ReplyTo: task.ID, RunID: task.RunID, CreatedAt: time.Now().UTC(),
		File: &storage.BotFile{Name: file.Name, Size: file.Size, State: "ready"}}, Digest: file.Digest}
	if task.Task.HostID != "local" {
		item.Job = &storage.BotJob{HostID: task.Task.HostID, DispatchID: task.Job.DispatchID, RemoteFile: file.ID}
		item.File.State = "available"
		if file.Size <= cfg.AutoFetchMB<<20 {
			item.File.State = "transferring"
		}
	}
	return s.Manager.Store.SaveBotEntry(ctx, item)
}

// The .part path is unique to a delivery. Range retries resume at the last
// written byte. Only an intact snapshot can be promoted to a download.
func (s *Server) receiveFile(ctx context.Context, cfg botConfig, peer botPeer, item *storage.BotEntry) error {
	if !validDigest(item.Digest) {
		return domain.E(domain.CodeInvalidArgument, "文件摘要无效")
	}
	dir, err := botDirectory(cfg.ID)
	if err != nil {
		return err
	}
	partial := filepath.Join(dir, jobKey(item.ID, item.Digest)+".part")
	file, err := os.OpenFile(partial, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	offset, err := file.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	if offset < item.File.Size {
		endpoint := peer.URL + "/v1/delegations/" + url.PathEscape(item.ReplyTo) + "/files/" + url.PathEscape(item.Job.RemoteFile)
		req, err := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
		if err != nil {
			return err
		}
		token, err := peer.token(cfg.ID)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
		resp, err := s.bot.client.Do(req)
		if err != nil {
			return err
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 404 || resp.StatusCode == 410 {
			return domain.E(domain.CodeAuthDenied, "文件已不可访问")
		}
		if resp.StatusCode == 206 && resp.Header.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", offset, item.File.Size-1, item.File.Size) {
			return domain.E(domain.CodeConflict, "执行机返回了错误的文件范围")
		}
		if resp.StatusCode != 206 && !(resp.StatusCode == 200 && offset == 0) {
			return domain.E(domain.CodeToolError, "执行机暂时无法提供文件")
		}
		if _, err = io.CopyN(file, resp.Body, item.File.Size-offset); err != nil {
			return err
		}
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	hash := sha256.New()
	n, err := io.Copy(hash, file)
	if err != nil {
		return err
	}
	if n != item.File.Size || hex.EncodeToString(hash.Sum(nil)) != item.Digest {
		_ = os.Remove(partial)
		return domain.E(domain.CodeConflict, "文件完整性校验失败")
	}
	if err = os.Rename(partial, filepath.Join(dir, item.Digest)); err != nil {
		return err
	}
	item.File.State = "ready"
	item.Job = nil
	return nil
}
