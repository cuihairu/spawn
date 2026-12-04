package handler

import (
	"net/http"
	"path/filepath"
	"strings"

	"github.com/tappi/tappi/services/game-catalog/internal/logic"
	"github.com/tappi/tappi/services/game-catalog/internal/svc"
	"github.com/tappi/tappi/services/game-catalog/internal/types"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// DownloadVersionHandler GP-105 controlled download: streams back a published
// platform-hosted package. http.ServeContent handles Range (resume/If-Range);
// X-Package-Sha256 lets the client verify integrity (F08). Only logged-in users
// can download; auth is enforced by the route middleware.
func DownloadVersionHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.VersionPathRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		res, err := logic.NewDownloadVersionLogic(withClientIP(r), svcCtx).Download(req.Id, req.VersionId, req.Channel)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		defer res.File.Close()

		w.Header().Set("X-Package-Sha256", strings.TrimPrefix(res.Version.Hash, "sha256:"))
		w.Header().Set("Content-Disposition",
			"attachment; filename=\""+attachmentName(res.Version.PackageName, res.Version.Version, res.Version.Id, res.Ext)+"\"")
		switch res.Ext {
		case ".apk":
			w.Header().Set("Content-Type", "application/vnd.android.package-archive")
		default:
			w.Header().Set("Content-Type", "application/octet-stream")
		}
		// ETag uses the content hash: after a package swap If-Range invalidates
		// automatically, so a resumed transfer never stitches onto a stale package.
		w.Header().Set("ETag", "\""+strings.TrimPrefix(res.Version.Hash, "sha256:")+"\"")
		http.ServeContent(w, r, filepath.Base(res.Version.Id+res.Ext), res.ModTime, res.File)
	}
}

// attachmentName builds the download file name: package-version-versionId<ext>;
// an empty package name falls back to the game id. Quotes, slashes and similar
// characters are replaced to avoid Content-Disposition injection.
func attachmentName(packageName, version, versionId, ext string) string {
	base := strings.TrimSpace(packageName)
	if base == "" {
		base = "package"
	}
	name := base + "-" + version + "-" + versionId + ext
	return strings.Map(func(r rune) rune {
		if r == '"' || r == '\\' || r == '/' || r < 0x20 {
			return '-'
		}
		return r
	}, name)
}
