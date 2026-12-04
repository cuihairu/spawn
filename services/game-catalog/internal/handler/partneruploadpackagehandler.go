package handler

import (
	"io"
	"mime/multipart"
	"net/http"

	"github.com/tappi/tappi/services/game-catalog/internal/logic"
	"github.com/tappi/tappi/services/game-catalog/internal/svc"

	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/rest/pathvar"
)

// PartnerUploadPackageHandler GP-105 lets a partner upload a platform-hosted
// package (multipart, file field "file"). It bypasses httpx.Parse: with a
// multipart content type Parse buffers the form first and consumes the request
// body before the stream can be read. Path params are read directly via
// pathvar and the package stream is handed straight to the logic layer to
// persist (the 2 GiB cap is enforced by PackageStore).
func PartnerUploadPackageHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		vars := pathvar.Vars(r)
		gameId, versionId := vars["id"], vars["versionId"]

		mr, err := r.MultipartReader()
		if err != nil {
			httpx.ErrorCtx(r.Context(), w,
				logic.NewAPIError(http.StatusBadRequest, "multipart/form-data request required"))
			return
		}
		var fileName string
		var filePart *multipart.Part
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				httpx.ErrorCtx(r.Context(), w,
					logic.NewAPIError(http.StatusBadRequest, "failed to parse multipart request"))
				return
			}
			if part.FormName() == "file" {
				fileName = part.FileName()
				filePart = part
				break
			}
			// Drain non-file fields before continuing so parser state stays consistent
			_, _ = io.Copy(io.Discard, part)
			_ = part.Close()
		}
		if filePart == nil {
			httpx.ErrorCtx(r.Context(), w,
				logic.NewAPIError(http.StatusBadRequest, "missing file field"))
			return
		}
		defer filePart.Close()

		resp, err := logic.NewPartnerLogic(withClientIP(r), svcCtx).
			UploadPackage(gameId, versionId, fileName, filePart)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}
