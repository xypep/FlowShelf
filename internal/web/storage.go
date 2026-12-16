package web

import (
	"errors"
	"net/http"
	"strings"

	sizes "github.com/xypep/flowshelf/internal/limits"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/uploads"
	"github.com/xypep/flowshelf/internal/users"
	"github.com/xypep/flowshelf/internal/validation"
	"github.com/xypep/flowshelf/web/templates"
)

// quotaField is the form control name of a role's quota.
const quotaField = "quota_"

// storageAdminData loads the storage settings page: the instance rules,
// what the disk holds, and the quota of every role that may upload.
func (s *Server) storageAdminData(r *http.Request) (templates.StorageAdmin, error) {
	ctx := r.Context()
	data := templates.StorageAdmin{InstanceLimit: s.uploads.MaxBytes()}
	types, err := s.uploads.InstanceTypes(ctx)
	if err != nil {
		return data, err
	}
	data.Types = types.String()
	totals, err := s.files.Totals(ctx)
	if err != nil {
		return data, err
	}
	data.Files, data.Bytes = totals.Blobs, totals.Bytes
	roles, err := s.users.ListRoles(ctx)
	if err != nil {
		return data, err
	}
	for _, role := range roles {
		// A quota only matters for roles that can upload at all.
		if role.Level == store.LevelViewer {
			continue
		}
		row := templates.QuotaRow{Key: role.Key, Name: role.Name}
		if role.QuotaBytes != nil {
			row.Value = sizes.InputBytes(*role.QuotaBytes)
		}
		data.Quotas = append(data.Quotas, row)
	}
	return data, nil
}

// renderStorageAdmin renders the page after letting the caller put back
// what was typed into a rejected form.
func (s *Server) renderStorageAdmin(w http.ResponseWriter, r *http.Request, status int, mutate func(*templates.StorageAdmin)) {
	data, err := s.storageAdminData(r)
	if err != nil {
		s.serverError(w, r, "load storage settings", err)
		return
	}
	if mutate != nil {
		mutate(&data)
	}
	s.render(w, r, status, templates.StorageAdminPage(s.pageWithFlash(w, r, "Storage"), data))
}

func (s *Server) handleStorageAdmin(w http.ResponseWriter, r *http.Request) {
	s.renderStorageAdmin(w, r, http.StatusOK, nil)
}

func (s *Server) handleStorageTypes(w http.ResponseWriter, r *http.Request) {
	typed := r.PostFormValue("upload_types")
	err := s.uploads.SetInstanceTypes(r.Context(), subject(r), typed)
	var fieldErrs validation.Errors
	switch {
	case errors.As(err, &fieldErrs):
		s.renderStorageAdmin(w, r, http.StatusUnprocessableEntity, func(d *templates.StorageAdmin) {
			d.Types, d.TypesError = typed, fieldErrs["upload_types"]
		})
	case errors.Is(err, uploads.ErrForbidden):
		s.renderError(w, r, http.StatusForbidden)
	case err != nil:
		s.serverError(w, r, "save allowed file types", err)
	default:
		s.log.Info("allowed file types changed", "by", subject(r).UserID)
		s.redirectWithFlash(w, r, templates.StorageAdminPath, "file-types-saved")
	}
}

func (s *Server) handleStorageQuotas(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest)
		return
	}
	// Only fields the form really sent are changed.
	typed := map[string]string{}
	for name, values := range r.PostForm {
		if key, ok := strings.CutPrefix(name, quotaField); ok && len(values) > 0 {
			typed[key] = values[0]
		}
	}
	err := s.users.SetQuotas(r.Context(), typed)
	var fieldErrs users.FieldErrors
	switch {
	case errors.As(err, &fieldErrs):
		s.renderStorageAdmin(w, r, http.StatusUnprocessableEntity, func(d *templates.StorageAdmin) {
			for i, row := range d.Quotas {
				if value, sent := typed[row.Key]; sent {
					d.Quotas[i].Value, d.Quotas[i].Error = value, fieldErrs[row.Key]
				}
			}
		})
	case errors.Is(err, users.ErrNotFound):
		s.renderError(w, r, http.StatusNotFound)
	case err != nil:
		s.serverError(w, r, "save quotas", err)
	default:
		s.log.Info("storage quotas changed", "by", subject(r).UserID)
		s.redirectWithFlash(w, r, templates.StorageAdminPath, "quotas-saved")
	}
}
