package handler

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/tappi/tappi/services/api-gateway/internal/svc"
	"github.com/tappi/tappi/services/api-gateway/internal/upload"
	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/rest/pathvar"
)

// UploadHandler unified upload entry (POST /upload, after JWT): images pass magic-number
// validation, land on the local disk (option A), and return a "/uploads/..." URL; business services store the URL only.
type UploadResponse struct {
	Url string `json:"url"`
}

func UploadHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := extractToken(r.Header.Get("Authorization"))
		if token == "" {
			httpx.WriteJsonCtx(r.Context(), w, http.StatusUnauthorized,
				map[string]string{"error": "missing access token"})
			return
		}
		if _, err := svcCtx.UploadAuth.ParseToken(token); err != nil {
			httpx.WriteJsonCtx(r.Context(), w, http.StatusUnauthorized,
				map[string]string{"error": "invalid access token"})
			return
		}

		url, err := svcCtx.UploadStore.SaveImage(r, "file")
		if err != nil {
			var tooLarge *upload.MaxUploadError
			if errors.As(err, &tooLarge) {
				httpx.WriteJsonCtx(r.Context(), w, http.StatusRequestEntityTooLarge,
					map[string]string{"error": err.Error()})
				return
			}
			httpx.WriteJsonCtx(r.Context(), w, http.StatusBadRequest,
				map[string]string{"error": err.Error()})
			return
		}
		httpx.OkJsonCtx(r.Context(), w, UploadResponse{Url: url})
	}
}

// UploadsFileHandler static hosting of uploaded images (GET /uploads/:file): the filename passes the
// allowlist before the path is joined, preventing path traversal and arbitrary file reads.
func UploadsFileHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		vars := pathvar.Vars(r)
		target := upload.SafeResolve(svcCtx.UploadStore.Dir, vars["file"])
		if target == "" {
			http.NotFound(w, r)
			return
		}
		f, err := os.Open(target)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		http.ServeContent(w, r, filepath.Base(target), time.Time{}, f)
	}
}
