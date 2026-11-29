package transport

import (
	"net/http"
	"sync"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/imageinput"
	"github.com/BrianOGG/cloud-harness/internal/provider"
)

const maxDraftImages = 10

// Uploads live only until send or expiry. The ordinary JSON, auth and body
// limits apply to each chunk, including when the caller uses chunked transfer.
type imageUploads struct {
	mu    sync.Mutex
	items map[string]*imageUpload
}
type imageUpload struct {
	session  string
	data     []byte
	image    provider.Image
	timer    *time.Timer
	reserved bool
}

type imageChunk struct {
	ID     string `json:"id"`
	Size   int    `json:"size"`
	Offset int    `json:"offset"`
	Data   []byte `json:"data"`
}

func (s *Server) imageChunk(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("id")
	if _, err := s.Manager.Store.GetSession(r.Context(), session); err != nil {
		writeErr(w, err)
		return
	}
	var body imageChunk
	if err := decode(r, &body); err != nil {
		writeErr(w, err)
		return
	}
	id, err := s.uploads.append(session, body)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": id})
}

func (u *imageUploads) append(session string, chunk imageChunk) (string, error) {
	if chunk.Size <= 0 || chunk.Size > provider.MaxImageBytes || chunk.Offset < 0 || len(chunk.Data) == 0 || chunk.Offset > chunk.Size-len(chunk.Data) {
		return "", domain.E(domain.CodeInvalidArgument, "图片分块或大小无效（每张最多 10 MiB）")
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	id := chunk.ID
	var item *imageUpload
	if id == "" {
		if chunk.Offset != 0 {
			return "", domain.E(domain.CodeInvalidArgument, "图片起始位置无效")
		}
		var total, sessionSize, sessionCount int
		for _, item := range u.items {
			total += cap(item.data)
			if item.session == session {
				sessionSize += cap(item.data)
				sessionCount++
			}
		}
		if len(u.items) >= 100 || sessionCount >= maxDraftImages || total+chunk.Size > 128<<20 || sessionSize+chunk.Size > provider.MaxImagesTotalBytes {
			return "", domain.E(domain.CodeInvalidArgument, "待发送图片已达上限（每轮最多 10 张、20 MiB）")
		}
		if u.items == nil {
			u.items = make(map[string]*imageUpload)
		}
		id = domain.NewID("img_")
		item = &imageUpload{session: session, data: make([]byte, 0, chunk.Size)}
		item.timer = time.AfterFunc(10*time.Minute, func() { u.remove(session, id) })
		u.items[id] = item
	} else {
		item = u.items[id]
		if item == nil || item.session != session {
			return "", domain.E(domain.CodeNotFound, "图片不存在或已过期")
		}
		if cap(item.data) != chunk.Size || len(item.data) != chunk.Offset {
			return "", domain.E(domain.CodeConflict, "图片上传位置不匹配")
		}
	}
	item.data = append(item.data, chunk.Data...)
	if len(item.data) == chunk.Size {
		image, err := imageinput.Upload(item.data)
		if err != nil {
			item.timer.Stop()
			delete(u.items, id)
			return "", err
		}
		item.image = image
	}
	return id, nil
}

func (u *imageUploads) remove(session, id string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if item := u.items[id]; item != nil && item.session == session {
		item.timer.Stop()
		delete(u.items, id)
	}
}

func (s *Server) discardImage(w http.ResponseWriter, r *http.Request) {
	s.uploads.remove(r.PathValue("id"), r.PathValue("image"))
	w.WriteHeader(http.StatusNoContent)
}

func (u *imageUploads) reserve(session string, ids []string) ([]provider.Image, func(bool), error) {
	if len(ids) > maxDraftImages {
		return nil, nil, domain.E(domain.CodeInvalidArgument, "每轮最多可附加 10 张图片")
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	images := make([]provider.Image, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		item := u.items[id]
		if seen[id] || item == nil || item.session != session || item.reserved || !item.image.Uploaded {
			return nil, nil, domain.E(domain.CodeInvalidArgument, "图片未上传完成、已过期或不属于此对话")
		}
		seen[id] = true
		images = append(images, item.image)
	}
	for _, id := range ids {
		u.items[id].reserved = true
	}
	release := func(accepted bool) {
		u.mu.Lock()
		defer u.mu.Unlock()
		for _, id := range ids {
			if item := u.items[id]; item != nil {
				if accepted {
					item.timer.Stop()
					delete(u.items, id)
				} else {
					item.reserved = false
				}
			}
		}
	}
	return images, release, nil
}
