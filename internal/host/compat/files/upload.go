package files

import (
	"errors"
	"fmt"
	"io"
	"net/http"

	filesapp "github.com/mochyai/mochy/internal/files/app"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
)

type uploadMeta struct {
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	ContentType string `json:"content_type"`
}

type uploadResponse struct {
	S3Key string     `json:"s3_key"`
	Meta  uploadMeta `json:"meta"`
}

// upload stores the multipart file field as an attachment keyed by the
// form's path and the file's name (old UserScopedS3KeyWithPath), and at
// that path of the cloud space; a name with nothing left after cleaning is
// "uploaded_file", as old.
func (d *deps) upload(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	maxBytes := d.uploadLimit()
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes+multipartHeadroom)
	if err := r.ParseMultipartForm(maxBytes); err != nil {
		if mbe := (*http.MaxBytesError)(nil); errors.As(err, &mbe) {
			fail(w, http.StatusRequestEntityTooLarge, codeTooLarge, fmt.Sprintf("file too large: max %d bytes", maxBytes))
			return
		}
		fail(w, http.StatusBadRequest, codeNoFile, "failed to parse multipart form: "+err.Error())
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		fail(w, http.StatusBadRequest, codeNoFile, "file field is required: "+err.Error())
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		fail(w, http.StatusInternalServerError, codeUploadFailed, "failed to read file: "+err.Error())
		return
	}
	if int64(len(data)) > maxBytes {
		fail(w, http.StatusRequestEntityTooLarge, codeTooLarge, fmt.Sprintf("file too large: max %d bytes", maxBytes))
		return
	}
	ct := header.Header.Get("Content-Type")
	if ct == "" {
		ct = http.DetectContentType(data)
	}
	kind := filesapp.UploadFile
	if _, image := filesdomain.ImageMediaType(ct); image {
		kind = filesapp.UploadImage
	}
	name := filesdomain.CleanName(header.Filename)
	if name == "" {
		name = "uploaded_file"
	}
	up := filesapp.UploadRequest{Actor: filesdomain.Actor{Owner: p.Owner},
		Kind: kind, Dir: r.FormValue("path"), Filename: name, MediaType: ct, Data: data}
	var m filesapp.ObjectMeta
	if d.space != nil {
		m, err = d.space.Upload(r.Context(), up)
	} else {
		m, err = d.files.Upload(r.Context(), up)
	}
	switch {
	case errors.Is(err, filesdomain.ErrTooLarge):
		fail(w, http.StatusRequestEntityTooLarge, codeTooLarge, fmt.Sprintf("file too large: max %d bytes", maxBytes))
		return
	case err != nil:
		d.log.ErrorContext(r.Context(), "compat/files: upload", "err", err)
		fail(w, http.StatusInternalServerError, codeUploadFailed, "failed to upload to S3: "+err.Error())
		return
	}
	kit.JSON(w, http.StatusOK, uploadResponse{S3Key: m.Key, Meta: uploadMeta{Name: m.Name, Size: m.Size, ContentType: ct}})
}
