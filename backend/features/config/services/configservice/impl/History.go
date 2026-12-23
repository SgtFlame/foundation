package impl

import (
	"cmp"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/config"
	"github.com/SgtFlame/foundation/backend/features/config/services/configservice"
)

// maxHistory bounds what one History reads.
const maxHistory = 200

// History lists what was changed of the deployment's and the tenants'
// settings, never to what.
func (s *service) History(args configservice.HistoryArgs) configservice.HistoryResponse {
	on := authz.Tenant(args.Principal)
	if err := authz.Check(args.Context(), args.Principal, "infra.read", on).Err("infra.read", on); err != nil {
		return configservice.HistoryResponse{Common: *args.Fail(authz.Status, err)}
	}
	var rows []struct {
		config.ConfigurationRevision
		Scope, Section string
	}
	to := args.To
	if to.IsZero() {
		to = time.Now()
	}
	// A person's own settings are theirs: only what everybody shares
	err := s.db.WithContext(args.Context()).Table("configuration_revisions AS r").
		Select("r.*, c.scope, c.section").Joins("JOIN configurations AS c ON c.id = r.configuration_id").
		Where("r.created_at >= ? AND r.created_at <= ? AND c.scope NOT LIKE ?", args.From, to, "user:%").
		Order("r.created_at DESC").Limit(maxHistory).Scan(&rows).Error
	if err != nil {
		return configservice.HistoryResponse{Common: *args.Fail(http.StatusInternalServerError, log.Wrap(err))}
	}
	all, _ := config.SectionsFor(args.Context(), s.registry, args.Principal.TenantID)
	resp := configservice.HistoryResponse{Common: features.OK(), Changes: []configservice.Change{}}
	for _, r := range rows {
		c := configservice.Change{At: r.CreatedAt, Scope: r.Scope, Section: r.Section, Title: r.Section, By: r.UpdatedBy}
		if i := slices.IndexFunc(all, func(sec config.Section) bool { return sec.ID == r.Section }); i >= 0 {
			c.Title = all[i].Title
		}
		var before config.ConfigurationRevision
		err := s.db.WithContext(args.Context()).Where("configuration_id = ? AND revision < ?", r.ConfigurationID, r.Revision).
			Order("revision DESC").Limit(1).Find(&before).Error
		if err != nil {
			return configservice.HistoryResponse{Common: *args.Fail(http.StatusInternalServerError, log.Wrap(err))}
		}
		var now, was any
		_ = json.Unmarshal([]byte(r.Value), &now)
		_ = json.Unmarshal([]byte(cmp.Or(before.Value, "{}")), &was)
		c.Paths = differ("", was, now, nil)
		slices.Sort(c.Paths)
		resp.Changes = append(resp.Changes, c)
	}
	return resp
}

// differ adds the paths at which two values differ, lists as a whole.
func differ(path string, was, now any, to []string) []string {
	a, isA := was.(map[string]any)
	b, isB := now.(map[string]any)
	secret := func(m map[string]any) bool {
		for k := range m {
			if strings.HasPrefix(k, "$") {
				return true
			}
		}
		return false
	}
	if !isA && was == nil && isB && !secret(b) {
		a, isA = map[string]any{}, true
	}
	if !isB && now == nil && isA && !secret(a) {
		b, isB = map[string]any{}, true
	}
	if isA && isB && !secret(a) && !secret(b) {
		for k, v := range a {
			to = differ(config.Join(path, k), v, b[k], to)
		}
		for k, v := range b {
			if _, both := a[k]; !both {
				to = differ(config.Join(path, k), nil, v, to)
			}
		}
		return to
	}
	if !reflect.DeepEqual(was, now) {
		to = append(to, path)
	}
	return to
}
