package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

var ErrForbidden = errors.New("forbidden")

var AllHealthMetrics = []string{"height", "weight", "temperature", "blood_pressure", "blood_sugar", "vision"}
var DefaultChildHealthMetrics = []string{"height", "weight", "temperature", "vision"}

func NormalizeParentHealthRole(raw string) string {
	switch strings.TrimSpace(strings.ToLower(raw)) {
	case "viewer", "readonly", "read_only":
		return "viewer"
	default:
		return "editor"
	}
}

type ParentPermissions struct {
	IsOwner         bool
	CanManageTasks  bool
	CanManageFamily bool
	HealthRole      string
}

func (s *Store) getParentPermissionsLocked(tx *Tx, familyID, parentID string) ParentPermissions {
	perms := ParentPermissions{CanManageTasks: true, CanManageFamily: true, HealthRole: "editor"}
	_ = tx.QueryRow(
		"SELECT COALESCE(is_owner, 0), COALESCE(can_manage_tasks, 1), COALESCE(can_manage_family, 1), COALESCE(health_role, 'editor') FROM parents WHERE id = ? AND family_id = ?",
		func(r SQLiteRow) error {
			isOwner := r.Int(0) != 0
			perms = ParentPermissions{
				IsOwner:         isOwner,
				CanManageTasks:  isOwner || r.Int(1) != 0,
				CanManageFamily: isOwner || r.Int(2) != 0,
				HealthRole:      NormalizeParentHealthRole(r.String(3)),
			}
			if isOwner {
				perms.HealthRole = "editor"
			}
			return nil
		}, parentID, familyID,
	)
	return perms
}

func (s *Store) GetParentPermissions(familyID, parentID string) ParentPermissions {
	perms := ParentPermissions{CanManageTasks: true, CanManageFamily: true, HealthRole: "editor"}
	_ = s.db.WithLock(func(tx *Tx) error {
		perms = s.getParentPermissionsLocked(tx, familyID, parentID)
		return nil
	})
	return perms
}

func (s *Store) getParentHealthRoleLocked(tx *Tx, familyID, parentID string) string {
	return s.getParentPermissionsLocked(tx, familyID, parentID).HealthRole
}

func (s *Store) GetParentHealthRole(familyID, parentID string) string {
	return s.GetParentPermissions(familyID, parentID).HealthRole
}

func isValidHealthMetric(m string) bool {
	for _, k := range AllHealthMetrics {
		if k == m {
			return true
		}
	}
	return false
}

func NormalizeChildHealthMetrics(raw []string) []string {
	seen := make(map[string]bool)
	for _, item := range raw {
		clean := strings.TrimSpace(strings.ToLower(item))
		if isValidHealthMetric(clean) {
			seen[clean] = true
		}
	}
	out := make([]string, 0, len(seen))
	for _, canonical := range AllHealthMetrics {
		if seen[canonical] {
			out = append(out, canonical)
		}
	}
	return out
}

func parseChildHealthMetricsJSON(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return append([]string(nil), DefaultChildHealthMetrics...)
	}
	var list []string
	if err := json.Unmarshal([]byte(trimmed), &list); err != nil {
		return append([]string(nil), DefaultChildHealthMetrics...)
	}
	return NormalizeChildHealthMetrics(list)
}

func encodeChildHealthMetricsJSON(raw []string) string {
	norm := NormalizeChildHealthMetrics(raw)
	b, err := json.Marshal(norm)
	if err != nil {
		return "[]"
	}
	return string(b)
}

type healthMetricSpec struct {
	Label      string
	Unit       string
	Min1       float64
	Max1       float64
	HasVal2    bool
	Min2       float64
	Max2       float64
	Min3       float64
	Max3       float64
	DefaultCtx string
}

var healthMetricSpecs = map[string]healthMetricSpec{
	"height":         {Label: "身高", Unit: "cm", Min1: 30, Max1: 250},
	"weight":         {Label: "体重", Unit: "kg", Min1: 2, Max1: 300},
	"temperature":    {Label: "体温", Unit: "°C", Min1: 34.0, Max1: 43.0, DefaultCtx: "腋温"},
	"blood_pressure": {Label: "血压", Unit: "mmHg", Min1: 40, Max1: 280, HasVal2: true, Min2: 25, Max2: 200, Min3: 30, Max3: 240, DefaultCtx: "静息"},
	"blood_sugar":    {Label: "血糖", Unit: "mmol/L", Min1: 0.5, Max1: 40.0, DefaultCtx: "空腹"},
	"vision":         {Label: "视力", Unit: "", Min1: -20.0, Max1: 20.0, HasVal2: true, Min2: -20.0, Max2: 20.0, DefaultCtx: "5分制"},
}

type HealthMemberDTO struct {
	ID             string   `json:"id"`
	MemberType     string   `json:"member_type"` // parent | child
	Name           string   `json:"name"`
	AvatarIdx      int      `json:"avatar_idx"`
	AvatarURL      string   `json:"avatar_url"`
	Age            int      `json:"age,omitempty"`
	HealthRole     string   `json:"health_role,omitempty"`
	AllowedMetrics []string `json:"allowed_metrics"`
	CanEdit        bool     `json:"can_edit"`
	IsSelf         bool     `json:"is_self"`
}

type HealthRecordDTO struct {
	ID             string   `json:"id"`
	MemberType     string   `json:"member_type"`
	MemberID       string   `json:"member_id"`
	MemberName     string   `json:"member_name,omitempty"`
	MetricType     string   `json:"metric_type"`
	Val1           float64  `json:"val1"`
	Val2           *float64 `json:"val2,omitempty"`
	Val3           *float64 `json:"val3,omitempty"`
	Unit           string   `json:"unit"`
	ContextTag     string   `json:"context_tag"`
	StatusTag      string   `json:"status_tag,omitempty"`
	MeasuredDate   string   `json:"measured_date"`
	MeasuredTime   string   `json:"measured_time"`
	MeasuredAt     int64    `json:"measured_at"`
	Note           string   `json:"note,omitempty"`
	HasPhoto       bool     `json:"has_photo"`
	PhotoURL       string   `json:"photo_url,omitempty"`
	PrivateOnly    bool     `json:"private_only"`
	RecordedByType string   `json:"recorded_by_type"`
	RecordedByID   string   `json:"recorded_by_id"`
	RecordedByName string   `json:"recorded_by_name"`
	RefLevel       string   `json:"ref_level"`
	RefHint        string   `json:"ref_hint,omitempty"`
	CanModify      bool     `json:"can_modify"`
	CreatedAt      int64    `json:"created_at"`
}

type HealthBMISummary struct {
	BMI          float64 `json:"bmi"`
	HeightCm     float64 `json:"height_cm"`
	WeightKg     float64 `json:"weight_kg"`
	HeightDate   string  `json:"height_date"`
	WeightDate   string  `json:"weight_date"`
	Category     string  `json:"category"`
	ReferenceTip string  `json:"reference_tip"`
}

type HealthMetricLatestDTO struct {
	MetricType string           `json:"metric_type"`
	Latest     *HealthRecordDTO `json:"latest,omitempty"`
	DeltaVal1  *float64         `json:"delta_val1,omitempty"`
}

type HealthTrendPoint struct {
	MeasuredDate string   `json:"measured_date"`
	MeasuredTime string   `json:"measured_time"`
	MeasuredAt   int64    `json:"measured_at"`
	Val1         float64  `json:"val1"`
	Val2         *float64 `json:"val2,omitempty"`
	Val3         *float64 `json:"val3,omitempty"`
	ContextTag   string   `json:"context_tag,omitempty"`
}

type HealthOverviewDTO struct {
	Members        []HealthMemberDTO                 `json:"members"`
	SelectedMember HealthMemberDTO                   `json:"selected_member"`
	CurrentRole    string                            `json:"current_role"`
	RangeKey       string                            `json:"range"`
	Records        []HealthRecordDTO                 `json:"records"`
	Summary        map[string]*HealthMetricLatestDTO `json:"summary"`
	BMI            *HealthBMISummary                 `json:"bmi,omitempty"`
	Series         map[string][]HealthTrendPoint     `json:"series"`
	BMISeries      []HealthTrendPoint                `json:"bmi_series"`
}

type HealthRecordInput struct {
	MemberType   string   `json:"member_type"`
	MemberID     string   `json:"member_id"`
	MetricType   string   `json:"metric_type"`
	Val1         *float64 `json:"val1"`
	Val2         *float64 `json:"val2"`
	Val3         *float64 `json:"val3"`
	ContextTag   string   `json:"context_tag"`
	StatusTag    string   `json:"status_tag"`
	MeasuredDate string   `json:"measured_date"`
	MeasuredTime string   `json:"measured_time"`
	Note         string   `json:"note"`
	PhotoData    *string  `json:"photo_data"`
	PrivateOnly  *bool    `json:"private_only"`
}

type CreateHealthResult struct {
	Record     HealthRecordDTO `json:"record"`
	PetMessage string          `json:"pet_message,omitempty"`
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }
func round2(v float64) float64 { return math.Round(v*100) / 100 }

func EvaluateHealthStatus(metricType string, val1 float64, val2 *float64, ctxTag, memberType string) (level, hint string) {
	switch metricType {
	case "temperature":
		switch {
		case val1 >= 38.5:
			return "high", "高热状态，注意物理/遵医嘱降温并多补水"
		case val1 >= 37.3:
			return "borderline", "略高于常规体温，建议间隔复测观察"
		case val1 < 36.0:
			return "low", "体温偏低，注意保暖"
		default:
			return "normal", "体温在常见参考范围内"
		}
	case "blood_pressure":
		if val2 == nil {
			return "normal", ""
		}
		sbp, dbp := val1, *val2
		switch {
		case sbp >= 140 || dbp >= 90:
			return "high", "血压偏高（参考 ≥140/90 mmHg），建议静息后复测"
		case sbp >= 120 || dbp >= 80:
			return "borderline", "正常高值区间（120~139 / 80~89 mmHg）"
		case sbp < 90 || dbp < 60:
			return "low", "血压偏低（参考 <90/60 mmHg），留意头晕乏力"
		default:
			return "normal", "理想血压参考区间（<120/80 mmHg）"
		}
	case "blood_sugar":
		isPost := strings.Contains(ctxTag, "餐后")
		if val1 < 3.9 {
			return "low", "血糖偏低（<3.9 mmol/L），注意及时补充能量"
		}
		if isPost {
			if val1 >= 11.1 {
				return "high", "餐后血糖偏高（≥11.1 mmol/L），建议复查"
			}
			if val1 >= 7.8 {
				return "borderline", "餐后血糖偏临界（≥7.8 mmol/L）"
			}
			return "normal", "餐后参考正常区间（<7.8 mmol/L）"
		}
		if val1 >= 7.0 {
			return "high", "空腹/餐前偏高（≥7.0 mmol/L），建议咨询医生"
		}
		if val1 >= 6.1 {
			return "borderline", "空腹/餐前临界区间（6.1~6.9 mmol/L）"
		}
		return "normal", "空腹参考正常区间（3.9~6.0 mmol/L）"
	case "height":
		if memberType == "child" {
			return "normal", "记录成长瞬间"
		}
		return "normal", ""
	case "weight":
		return "normal", ""
	case "vision":
		if val2 != nil && (strings.Contains(ctxTag, "5") || ctxTag == "") && (val1 >= 3.0 && val1 <= 5.5) && (*val2 >= 3.0 && *val2 <= 5.5) {
			if val1 < 4.9 || *val2 < 4.9 {
				return "borderline", "5分制低于 4.9，注意科学用眼与定期复查"
			}
			return "normal", "5分制视力良好（≥4.9）"
		}
		return "normal", ""
	}
	return "normal", ""
}

func ComputeBMI(weightKg, heightCm float64, memberType string, age int) (bmi float64, category, tip string) {
	if weightKg <= 0 || heightCm <= 0 {
		return 0, "", ""
	}
	hM := heightCm / 100.0
	bmi = round1(weightKg / (hM * hM))
	if memberType == "child" {
		return bmi, "儿童成长 BMI", fmt.Sprintf("%d 岁儿童体型受发育阶段影响较大，请结合年龄与儿保生长曲线综合参考。", NormalizeAge(age))
	}
	switch {
	case bmi < 18.5:
		return bmi, "偏瘦 (<18.5)", "成人常见参考区间约 18.5~23.9，注意均衡营养。"
	case bmi < 24.0:
		return bmi, "正常 (18.5~23.9)", "处于成人常见健康参考区间 18.5~23.9。"
	case bmi < 28.0:
		return bmi, "偏重 (24.0~27.9)", "成人常见参考区间约 18.5~23.9，可适度结合有氧运动。"
	default:
		return bmi, "偏高 (≥28.0)", "超出成人常见参考区间，建议均衡饮食与规律运动。"
	}
}

func parseMeasuredDateTime(dateRaw, timeRaw string) (string, string, int64, error) {
	d := sanitizeDate(dateRaw)
	tStr := strings.TrimSpace(timeRaw)
	if len(tStr) != 5 || tStr[2] != ':' {
		tStr = time.Now().Format("15:04")
	} else {
		if _, err := time.Parse("15:04", tStr); err != nil {
			tStr = time.Now().Format("15:04")
		}
	}
	parsed, err := time.ParseInLocation("2006-01-02 15:04", d+" "+tStr, time.Local)
	if err != nil {
		return "", "", 0, errors.New("测量日期或时间格式无效")
	}
	return d, tStr, parsed.UnixMilli(), nil
}

func validateHealthInput(in HealthRecordInput) (metric string, val1 float64, val2 *float64, val3 *float64, unit, ctxTag, statusTag string, err error) {
	metric = strings.TrimSpace(strings.ToLower(in.MetricType))
	spec, ok := healthMetricSpecs[metric]
	if !ok {
		return "", 0, nil, nil, "", "", "", errors.New("不支持的健康指标类型")
	}
	if in.Val1 == nil || math.IsNaN(*in.Val1) || math.IsInf(*in.Val1, 0) {
		return "", 0, nil, nil, "", "", "", fmt.Errorf("请填写有效的%s数值", spec.Label)
	}
	val1 = round2(*in.Val1)
	if val1 < spec.Min1 || val1 > spec.Max1 {
		return "", 0, nil, nil, "", "", "", fmt.Errorf("%s数值超出合理范围（%.1f ~ %.1f %s）", spec.Label, spec.Min1, spec.Max1, spec.Unit)
	}
	if spec.HasVal2 {
		if in.Val2 == nil || math.IsNaN(*in.Val2) || math.IsInf(*in.Val2, 0) {
			if metric == "blood_pressure" {
				return "", 0, nil, nil, "", "", "", errors.New("血压需同时填写收缩压（高压）和舒张压（低压）")
			}
			return "", 0, nil, nil, "", "", "", errors.New("视力需同时填写左眼和右眼数值")
		}
		v2 := round2(*in.Val2)
		if v2 < spec.Min2 || v2 > spec.Max2 {
			return "", 0, nil, nil, "", "", "", fmt.Errorf("%s第二项数值超出合理范围（%.1f ~ %.1f）", spec.Label, spec.Min2, spec.Max2)
		}
		if metric == "blood_pressure" && v2 >= val1 {
			return "", 0, nil, nil, "", "", "", errors.New("收缩压（高压）需大于舒张压（低压）")
		}
		val2 = &v2
	}
	if metric == "blood_pressure" && in.Val3 != nil && *in.Val3 > 0 {
		v3 := round1(*in.Val3)
		if v3 < spec.Min3 || v3 > spec.Max3 {
			return "", 0, nil, nil, "", "", "", errors.New("心率脉搏请在 30~240 次/分范围内")
		}
		val3 = &v3
	}
	ctxTag = truncateRunes(strings.TrimSpace(in.ContextTag), 20)
	if ctxTag == "" {
		ctxTag = spec.DefaultCtx
	}
	statusTag = truncateRunes(strings.TrimSpace(in.StatusTag), 20)
	return metric, val1, val2, val3, spec.Unit, ctxTag, statusTag, nil
}

func healthCutoffMsForRange(rangeKey string) (normRange string, cutoffMs int64) {
	now := time.Now()
	switch strings.TrimSpace(strings.ToLower(rangeKey)) {
	case "90d", "3m":
		return "90d", now.AddDate(0, 0, -90).UnixMilli()
	case "365d", "1y":
		return "365d", now.AddDate(0, 0, -365).UnixMilli()
	case "all":
		return "all", 0
	default:
		return "30d", now.AddDate(0, 0, -30).UnixMilli()
	}
}

func (s *Store) loadFamilyHealthMembersLocked(tx *Tx, familyID, viewerRole, viewerID string) ([]HealthMemberDTO, string, error) {
	members := make([]HealthMemberDTO, 0)
	currentRole := "child"

	if viewerRole == "parent" {
		currentRole = s.getParentHealthRoleLocked(tx, familyID, viewerID)
		if err := tx.Query(
			"SELECT id, display_name, username, avatar_idx, LENGTH(avatar_data) > 0, avatar_updated_at, COALESCE(health_role, 'editor') FROM parents WHERE family_id = ? ORDER BY created_at ASC",
			func(r SQLiteRow) error {
				pid := r.String(0)
				name := strings.TrimSpace(r.String(1))
				if name == "" {
					name = r.String(2)
				}
				pRole := NormalizeParentHealthRole(r.String(6))
				isSelf := pid == viewerID
				members = append(members, HealthMemberDTO{
					ID:             pid,
					MemberType:     "parent",
					Name:           name,
					AvatarIdx:      clampAvatarIdx(r.Int(3)),
					AvatarURL:      avatarURL("parent", pid, r.Int(4) != 0, r.Int64(5)),
					HealthRole:     pRole,
					AllowedMetrics: append([]string(nil), AllHealthMetrics...),
					CanEdit:        currentRole == "editor" || isSelf,
					IsSelf:         isSelf,
				})
				return nil
			}, familyID,
		); err != nil {
			return nil, currentRole, err
		}

		if err := tx.Query(
			"SELECT id, name, avatar_idx, LENGTH(avatar_data) > 0, avatar_updated_at, age, COALESCE(health_metrics, '') FROM children WHERE family_id = ? ORDER BY created_at ASC",
			func(r SQLiteRow) error {
				cid := r.String(0)
				members = append(members, HealthMemberDTO{
					ID:             cid,
					MemberType:     "child",
					Name:           r.String(1),
					AvatarIdx:      clampAvatarIdx(r.Int(2)),
					AvatarURL:      avatarURL("child", cid, r.Int(3) != 0, r.Int64(4)),
					Age:            NormalizeAge(r.Int(5)),
					AllowedMetrics: parseChildHealthMetricsJSON(r.String(6)),
					CanEdit:        currentRole == "editor",
					IsSelf:         false,
				})
				return nil
			}, familyID,
		); err != nil {
			return nil, currentRole, err
		}
		return members, currentRole, nil
	}

	// 儿童账号仅可查看与记录自己的健康数据，且按配置限制是否开放血压/血糖
	err := tx.QueryRow(
		"SELECT id, name, avatar_idx, LENGTH(avatar_data) > 0, avatar_updated_at, age, COALESCE(health_metrics, '') FROM children WHERE id = ? AND family_id = ?",
		func(r SQLiteRow) error {
			cid := r.String(0)
			members = append(members, HealthMemberDTO{
				ID:             cid,
				MemberType:     "child",
				Name:           r.String(1),
				AvatarIdx:      clampAvatarIdx(r.Int(2)),
				AvatarURL:      avatarURL("child", cid, r.Int(3) != 0, r.Int64(4)),
				Age:            NormalizeAge(r.Int(5)),
				AllowedMetrics: parseChildHealthMetricsJSON(r.String(6)),
				CanEdit:        true,
				IsSelf:         true,
			})
			return nil
		}, viewerID, familyID,
	)
	if err != nil {
		return nil, currentRole, err
	}
	if len(members) == 0 {
		return nil, currentRole, ErrNotFound
	}
	return members, currentRole, nil
}

func computeBMISeriesFromRecords(allAsc []HealthRecordDTO, cutoffMs int64) []HealthTrendPoint {
	var heights, weights []HealthRecordDTO
	for _, r := range allAsc {
		switch r.MetricType {
		case "height":
			heights = append(heights, r)
		case "weight":
			weights = append(weights, r)
		}
	}
	if len(heights) == 0 || len(weights) == 0 {
		return nil
	}
	out := make([]HealthTrendPoint, 0, len(weights))
	for _, w := range weights {
		if cutoffMs > 0 && w.MeasuredAt < cutoffMs {
			continue
		}
		// 寻找同时间或之前最近一次身高，否则退化为最早一次身高
		matchedH := heights[0]
		for _, h := range heights {
			if h.MeasuredAt <= w.MeasuredAt {
				matchedH = h
			} else {
				break
			}
		}
		if matchedH.Val1 <= 0 {
			continue
		}
		hM := matchedH.Val1 / 100.0
		bmi := round1(w.Val1 / (hM * hM))
		out = append(out, HealthTrendPoint{
			MeasuredDate: w.MeasuredDate,
			MeasuredTime: w.MeasuredTime,
			MeasuredAt:   w.MeasuredAt,
			Val1:         bmi,
			ContextTag:   fmt.Sprintf("%.1fcm / %.1fkg", matchedH.Val1, w.Val1),
		})
	}
	return out
}

func (s *Store) GetHealthOverview(familyID, viewerRole, viewerID, reqMemberType, reqMemberID, metricFilter, rangeKey string) (*HealthOverviewDTO, error) {
	normRange, cutoffMs := healthCutoffMsForRange(rangeKey)
	cleanMetricFilter := strings.TrimSpace(strings.ToLower(metricFilter))
	var out *HealthOverviewDTO

	err := s.db.WithLock(func(tx *Tx) error {
		members, currentRole, err := s.loadFamilyHealthMembersLocked(tx, familyID, viewerRole, viewerID)
		if err != nil {
			return err
		}
		if len(members) == 0 {
			return ErrNotFound
		}

		// 默认优先选自己（家长选当前登录家长，儿童选自己）
		selected := members[0]
		if viewerRole == "parent" {
			found := false
			for _, m := range members {
				if reqMemberType != "" && reqMemberID != "" && m.MemberType == reqMemberType && m.ID == reqMemberID {
					selected = m
					found = true
					break
				}
			}
			if !found {
				for _, m := range members {
					if m.IsSelf {
						selected = m
						break
					}
				}
			}
		}

		allowedSet := make(map[string]bool)
		if viewerRole == "child" {
			for _, k := range selected.AllowedMetrics {
				allowedSet[k] = true
			}
		} else {
			for _, k := range AllHealthMetrics {
				allowedSet[k] = true
			}
		}

		allRecordsDesc := make([]HealthRecordDTO, 0)
		if err := tx.Query(`
			SELECT id, member_type, member_id, metric_type, val1, val2, val3, unit,
			       context_tag, status_tag, measured_date, measured_time, measured_at,
			       note, LENGTH(photo_data) > 0, private_only,
			       recorded_by_type, recorded_by_id, recorded_by_name, created_at
			FROM health_records
			WHERE family_id = ? AND member_type = ? AND member_id = ?
			ORDER BY measured_at DESC, created_at DESC
		`, func(r SQLiteRow) error {
			mType := r.String(3)
			if !allowedSet[mType] {
				return nil
			}
			priv := r.Int(15) != 0
			recByType := r.String(16)
			recByID := r.String(17)
			if priv && !(viewerRole == recByType && viewerID == recByID) {
				return nil
			}
			id := r.String(0)
			val1 := r.Float(4)
			val2 := r.NullableFloat(5)
			val3 := r.NullableFloat(6)
			ctxTag := r.String(8)
			hasPhoto := r.Int(14) != 0
			photoURL := ""
			if hasPhoto {
				photoURL = "/api/health-photo/" + id
			}
			refLv, refHint := EvaluateHealthStatus(mType, val1, val2, ctxTag, selected.MemberType)
			canMod := false
			if viewerRole == "parent" {
				canMod = (currentRole == "editor") || (selected.MemberType == "parent" && selected.ID == viewerID && recByType == "parent" && recByID == viewerID)
			} else if viewerRole == "child" {
				canMod = (recByType == "child" && recByID == viewerID)
			}
			allRecordsDesc = append(allRecordsDesc, HealthRecordDTO{
				ID:             id,
				MemberType:     r.String(1),
				MemberID:       r.String(2),
				MemberName:     selected.Name,
				MetricType:     mType,
				Val1:           val1,
				Val2:           val2,
				Val3:           val3,
				Unit:           r.String(7),
				ContextTag:     ctxTag,
				StatusTag:      r.String(9),
				MeasuredDate:   r.String(10),
				MeasuredTime:   r.String(11),
				MeasuredAt:     r.Int64(12),
				Note:           r.String(13),
				HasPhoto:       hasPhoto,
				PhotoURL:       photoURL,
				PrivateOnly:    priv,
				RecordedByType: recByType,
				RecordedByID:   recByID,
				RecordedByName: r.String(18),
				RefLevel:       refLv,
				RefHint:        refHint,
				CanModify:      canMod,
				CreatedAt:      r.Int64(19),
			})
			return nil
		}, familyID, selected.MemberType, selected.ID); err != nil {
			return err
		}

		// 计算各指标最新值及相对上一次的变化量（不受时间范围截断，便于计算身高/体重变化与 BMI）
		summary := make(map[string]*HealthMetricLatestDTO)
		for idx := range allRecordsDesc {
			rec := allRecordsDesc[idx]
			entry, exists := summary[rec.MetricType]
			if !exists {
				recCopy := rec
				summary[rec.MetricType] = &HealthMetricLatestDTO{
					MetricType: rec.MetricType,
					Latest:     &recCopy,
				}
			} else if entry.DeltaVal1 == nil {
				d := round2(entry.Latest.Val1 - rec.Val1)
				entry.DeltaVal1 = &d
			}
		}

		var bmiSummary *HealthBMISummary
		if hSum := summary["height"]; hSum != nil && hSum.Latest != nil {
			if wSum := summary["weight"]; wSum != nil && wSum.Latest != nil {
				bmiVal, cat, tip := ComputeBMI(wSum.Latest.Val1, hSum.Latest.Val1, selected.MemberType, selected.Age)
				if bmiVal > 0 {
					bmiSummary = &HealthBMISummary{
						BMI:          bmiVal,
						HeightCm:     hSum.Latest.Val1,
						WeightKg:     wSum.Latest.Val1,
						HeightDate:   hSum.Latest.MeasuredDate,
						WeightDate:   wSum.Latest.MeasuredDate,
						Category:     cat,
						ReferenceTip: tip,
					}
				}
			}
		}

		// 按时间正序构建趋势序列（按 range 过滤）
		allAsc := make([]HealthRecordDTO, len(allRecordsDesc))
		for i := range allRecordsDesc {
			allAsc[i] = allRecordsDesc[len(allRecordsDesc)-1-i]
		}
		sort.SliceStable(allAsc, func(i, j int) bool {
			if allAsc[i].MeasuredAt != allAsc[j].MeasuredAt {
				return allAsc[i].MeasuredAt < allAsc[j].MeasuredAt
			}
			return allAsc[i].CreatedAt < allAsc[j].CreatedAt
		})

		series := make(map[string][]HealthTrendPoint)
		for _, rec := range allAsc {
			if cutoffMs > 0 && rec.MeasuredAt < cutoffMs {
				continue
			}
			series[rec.MetricType] = append(series[rec.MetricType], HealthTrendPoint{
				MeasuredDate: rec.MeasuredDate,
				MeasuredTime: rec.MeasuredTime,
				MeasuredAt:   rec.MeasuredAt,
				Val1:         rec.Val1,
				Val2:         rec.Val2,
				Val3:         rec.Val3,
				ContextTag:   rec.ContextTag,
			})
		}
		bmiSeries := computeBMISeriesFromRecords(allAsc, cutoffMs)
		if bmiSeries == nil {
			bmiSeries = make([]HealthTrendPoint, 0)
		}

		filtered := make([]HealthRecordDTO, 0, len(allRecordsDesc))
		for _, rec := range allRecordsDesc {
			if cutoffMs > 0 && rec.MeasuredAt < cutoffMs {
				continue
			}
			if cleanMetricFilter != "" && cleanMetricFilter != "all" && rec.MetricType != cleanMetricFilter {
				continue
			}
			filtered = append(filtered, rec)
		}

		out = &HealthOverviewDTO{
			Members:        members,
			SelectedMember: selected,
			CurrentRole:    currentRole,
			RangeKey:       normRange,
			Records:        filtered,
			Summary:        summary,
			BMI:            bmiSummary,
			Series:         series,
			BMISeries:      bmiSeries,
		}
		return nil
	})
	return out, err
}

func (s *Store) checkHealthWritePermissionLocked(tx *Tx, familyID, actorRole, actorID, memberType, memberID, metricType string) (memberName, actorName string, err error) {
	if actorRole == "child" {
		if memberType != "child" || memberID != actorID {
			return "", "", fmt.Errorf("%w: 儿童账号仅可记录自己的健康数据", ErrForbidden)
		}
		var allowedRaw string
		if e := tx.QueryRow("SELECT name, COALESCE(health_metrics, '') FROM children WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
			memberName = r.String(0)
			allowedRaw = r.String(1)
			return nil
		}, memberID, familyID); e != nil {
			return "", "", ErrNotFound
		}
		allowed := parseChildHealthMetricsJSON(allowedRaw)
		okMetric := false
		for _, k := range allowed {
			if k == metricType {
				okMetric = true
				break
			}
		}
		if !okMetric {
			return "", "", fmt.Errorf("%w: 该指标暂未对儿童端开放，请家长在「儿童账号与发现页设置」中开启", ErrForbidden)
		}
		return memberName, memberName, nil
	}

	// 家长视角：查询操作者身份及权限
	var opRole string
	if e := tx.QueryRow("SELECT COALESCE(NULLIF(TRIM(display_name), ''), username), COALESCE(health_role, 'editor') FROM parents WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
		actorName = r.String(0)
		opRole = NormalizeParentHealthRole(r.String(1))
		return nil
	}, actorID, familyID); e != nil {
		return "", "", ErrForbidden
	}

	if opRole != "editor" && (memberType != "parent" || memberID != actorID) {
		return "", "", fmt.Errorf("%w: 当前为只读查看家长账号，仅支持查看全家数据及记录本人健康信息", ErrForbidden)
	}

	switch memberType {
	case "parent":
		if e := tx.QueryRow("SELECT COALESCE(NULLIF(TRIM(display_name), ''), username) FROM parents WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
			memberName = r.String(0)
			return nil
		}, memberID, familyID); e != nil {
			return "", "", ErrNotFound
		}
	case "child":
		if e := tx.QueryRow("SELECT name FROM children WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
			memberName = r.String(0)
			return nil
		}, memberID, familyID); e != nil {
			return "", "", ErrNotFound
		}
	default:
		return "", "", errors.New("仅支持为已有家庭家长或儿童成员录入健康记录")
	}
	return memberName, actorName, nil
}

func (s *Store) CreateHealthRecord(familyID, actorRole, actorID string, in HealthRecordInput) (*CreateHealthResult, error) {
	metric, val1, val2, val3, unit, ctxTag, statusTag, err := validateHealthInput(in)
	if err != nil {
		return nil, err
	}
	mDate, mTime, mAt, err := parseMeasuredDateTime(in.MeasuredDate, in.MeasuredTime)
	if err != nil {
		return nil, err
	}
	photoData := ""
	if in.PhotoData != nil && strings.TrimSpace(*in.PhotoData) != "" {
		clean, err := sanitizeCheckinPhotoData(*in.PhotoData)
		if err != nil {
			return nil, err
		}
		photoData = clean
	}
	memberType := strings.TrimSpace(strings.ToLower(in.MemberType))
	memberID := strings.TrimSpace(in.MemberID)
	if actorRole == "child" {
		memberType = "child"
		memberID = actorID
	}
	note := truncateRunes(strings.TrimSpace(in.Note), 240)
	priv := 0
	if in.PrivateOnly != nil && *in.PrivateOnly && actorRole == "parent" && memberType == "parent" && memberID == actorID {
		priv = 1
	}

	var out *CreateHealthResult
	err = s.db.WithTx(func(tx *Tx) error {
		memberName, actorName, err := s.checkHealthWritePermissionLocked(tx, familyID, actorRole, actorID, memberType, memberID, metric)
		if err != nil {
			return err
		}

		// 若儿童新增身高记录，对比之前最高/最近身高生成宠物温暖互动台词（不刷成长值）
		var prevHeight float64
		if memberType == "child" && metric == "height" {
			_ = tx.QueryRow(
				"SELECT val1 FROM health_records WHERE family_id = ? AND member_type = 'child' AND member_id = ? AND metric_type = 'height' ORDER BY measured_at DESC LIMIT 1",
				func(r SQLiteRow) error {
					prevHeight = r.Float(0)
					return nil
				}, familyID, memberID,
			)
		}

		recID := GenID("hlth_")
		ts := nowMs()
		if _, err := tx.Exec(`
			INSERT INTO health_records (
				id, family_id, member_type, member_id, metric_type,
				val1, val2, val3, unit, context_tag, status_tag,
				measured_date, measured_time, measured_at, note, photo_data, private_only,
				recorded_by_type, recorded_by_id, recorded_by_name, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			recID, familyID, memberType, memberID, metric,
			val1, nullableFloatArg(val2), nullableFloatArg(val3), unit, ctxTag, statusTag,
			mDate, mTime, mAt, note, photoData, priv,
			actorRole, actorID, actorName, ts, ts,
		); err != nil {
			return err
		}

		petMsg := ""
		if memberType == "child" && metric == "height" && prevHeight > 0 && val1 > prevHeight {
			petMsg = fmt.Sprintf("哇！你又长高了 %.1f cm，小树苗都没你长得快呢！", val1-prevHeight)
		} else if memberType == "child" {
			petMsg = "健康小账本记好啦，我会一直陪着你健康成长！"
		}
		refLv, refHint := EvaluateHealthStatus(metric, val1, val2, ctxTag, memberType)
		photoURL := ""
		if photoData != "" {
			photoURL = "/api/health-photo/" + recID
		}
		out = &CreateHealthResult{
			Record: HealthRecordDTO{
				ID:             recID,
				MemberType:     memberType,
				MemberID:       memberID,
				MemberName:     memberName,
				MetricType:     metric,
				Val1:           val1,
				Val2:           val2,
				Val3:           val3,
				Unit:           unit,
				ContextTag:     ctxTag,
				StatusTag:      statusTag,
				MeasuredDate:   mDate,
				MeasuredTime:   mTime,
				MeasuredAt:     mAt,
				Note:           note,
				HasPhoto:       photoData != "",
				PhotoURL:       photoURL,
				PrivateOnly:    priv != 0,
				RecordedByType: actorRole,
				RecordedByID:   actorID,
				RecordedByName: actorName,
				RefLevel:       refLv,
				RefHint:        refHint,
				CanModify:      true,
				CreatedAt:      ts,
			},
			PetMessage: petMsg,
		}
		return nil
	})
	return out, err
}

func nullableFloatArg(v *float64) any {
	if v == nil {
		return nil
	}
	return *v
}

func (s *Store) UpdateHealthRecord(familyID, actorRole, actorID, recordID string, in HealthRecordInput) (*HealthRecordDTO, error) {
	var out *HealthRecordDTO
	err := s.db.WithTx(func(tx *Tx) error {
		var curMemberType, curMemberID, curMetric, curCtx, curStatus, curDate, curTime, curNote, curPhoto, curRecByType, curRecByID, curRecByName string
		var curVal1 float64
		var curVal2, curVal3 *float64
		var curPriv int
		var curCreated int64
		if err := tx.QueryRow(`
			SELECT member_type, member_id, metric_type, val1, val2, val3, context_tag, status_tag,
			       measured_date, measured_time, note, photo_data, private_only,
			       recorded_by_type, recorded_by_id, recorded_by_name, created_at
			FROM health_records WHERE id = ? AND family_id = ?
		`, func(r SQLiteRow) error {
			curMemberType = r.String(0)
			curMemberID = r.String(1)
			curMetric = r.String(2)
			curVal1 = r.Float(3)
			curVal2 = r.NullableFloat(4)
			curVal3 = r.NullableFloat(5)
			curCtx = r.String(6)
			curStatus = r.String(7)
			curDate = r.String(8)
			curTime = r.String(9)
			curNote = r.String(10)
			curPhoto = r.String(11)
			curPriv = r.Int(12)
			curRecByType = r.String(13)
			curRecByID = r.String(14)
			curRecByName = r.String(15)
			curCreated = r.Int64(16)
			return nil
		}, recordID, familyID); err != nil {
			return ErrNotFound
		}

		// 权限校验：儿童只能改自己录的；只读家长只能改自己名下自己录的；编辑家长可改全员
		if actorRole == "child" {
			if curMemberType != "child" || curMemberID != actorID || curRecByType != "child" || curRecByID != actorID {
				return fmt.Errorf("%w: 儿童账号仅可修改自己提交的健康记录", ErrForbidden)
			}
		} else {
			opRole := s.getParentHealthRoleLocked(tx, familyID, actorID)
			if opRole != "editor" && (curMemberType != "parent" || curMemberID != actorID || curRecByType != "parent" || curRecByID != actorID) {
				return fmt.Errorf("%w: 只读查看家长仅可修改本人提交的健康记录", ErrForbidden)
			}
		}

		nextMetric := curMetric
		if strings.TrimSpace(in.MetricType) != "" {
			nextMetric = strings.TrimSpace(strings.ToLower(in.MetricType))
		}
		if _, _, err := s.checkHealthWritePermissionLocked(tx, familyID, actorRole, actorID, curMemberType, curMemberID, nextMetric); err != nil {
			return err
		}
		if in.Val1 == nil {
			in.Val1 = &curVal1
		}
		if in.Val2 == nil {
			in.Val2 = curVal2
		}
		if in.Val3 == nil {
			in.Val3 = curVal3
		}
		in.MetricType = nextMetric
		if strings.TrimSpace(in.ContextTag) == "" && nextMetric == curMetric {
			in.ContextTag = curCtx
		}
		if strings.TrimSpace(in.StatusTag) == "" && nextMetric == curMetric {
			in.StatusTag = curStatus
		}
		metric, val1, val2, val3, unit, ctxTag, statusTag, err := validateHealthInput(in)
		if err != nil {
			return err
		}
		if strings.TrimSpace(in.MeasuredDate) == "" {
			in.MeasuredDate = curDate
		}
		if strings.TrimSpace(in.MeasuredTime) == "" {
			in.MeasuredTime = curTime
		}
		mDate, mTime, mAt, err := parseMeasuredDateTime(in.MeasuredDate, in.MeasuredTime)
		if err != nil {
			return err
		}
		note := curNote
		if in.Note != "" || in.MeasuredDate != "" {
			note = truncateRunes(strings.TrimSpace(in.Note), 240)
		}
		if in.PhotoData != nil {
			if strings.TrimSpace(*in.PhotoData) == "" {
				curPhoto = ""
			} else {
				clean, err := sanitizeCheckinPhotoData(*in.PhotoData)
				if err != nil {
					return err
				}
				curPhoto = clean
			}
		}
		if in.PrivateOnly != nil && actorRole == "parent" && curMemberType == "parent" && curMemberID == actorID {
			if *in.PrivateOnly {
				curPriv = 1
			} else {
				curPriv = 0
			}
		}
		ts := nowMs()
		if _, err := tx.Exec(`
			UPDATE health_records
			SET metric_type = ?, val1 = ?, val2 = ?, val3 = ?, unit = ?,
			    context_tag = ?, status_tag = ?, measured_date = ?, measured_time = ?, measured_at = ?,
			    note = ?, photo_data = ?, private_only = ?, updated_at = ?
			WHERE id = ? AND family_id = ?
		`,
			metric, val1, nullableFloatArg(val2), nullableFloatArg(val3), unit,
			ctxTag, statusTag, mDate, mTime, mAt,
			note, curPhoto, curPriv, ts,
			recordID, familyID,
		); err != nil {
			return err
		}
		refLv, refHint := EvaluateHealthStatus(metric, val1, val2, ctxTag, curMemberType)
		photoURL := ""
		if curPhoto != "" {
			photoURL = "/api/health-photo/" + recordID
		}
		out = &HealthRecordDTO{
			ID:             recordID,
			MemberType:     curMemberType,
			MemberID:       curMemberID,
			MetricType:     metric,
			Val1:           val1,
			Val2:           val2,
			Val3:           val3,
			Unit:           unit,
			ContextTag:     ctxTag,
			StatusTag:      statusTag,
			MeasuredDate:   mDate,
			MeasuredTime:   mTime,
			MeasuredAt:     mAt,
			Note:           note,
			HasPhoto:       curPhoto != "",
			PhotoURL:       photoURL,
			PrivateOnly:    curPriv != 0,
			RecordedByType: curRecByType,
			RecordedByID:   curRecByID,
			RecordedByName: curRecByName,
			RefLevel:       refLv,
			RefHint:        refHint,
			CanModify:      true,
			CreatedAt:      curCreated,
		}
		return nil
	})
	return out, err
}

func (s *Store) DeleteHealthRecord(familyID, actorRole, actorID, recordID string) error {
	return s.db.WithTx(func(tx *Tx) error {
		var memberType, memberID, recByType, recByID string
		if err := tx.QueryRow(
			"SELECT member_type, member_id, recorded_by_type, recorded_by_id FROM health_records WHERE id = ? AND family_id = ?",
			func(r SQLiteRow) error {
				memberType = r.String(0)
				memberID = r.String(1)
				recByType = r.String(2)
				recByID = r.String(3)
				return nil
			}, recordID, familyID,
		); err != nil {
			return ErrNotFound
		}
		if actorRole == "child" {
			if memberType != "child" || memberID != actorID || recByType != "child" || recByID != actorID {
				return fmt.Errorf("%w: 儿童账号仅可删除自己记录的健康数据", ErrForbidden)
			}
		} else {
			opRole := s.getParentHealthRoleLocked(tx, familyID, actorID)
			if opRole != "editor" && (memberType != "parent" || memberID != actorID || recByType != "parent" || recByID != actorID) {
				return fmt.Errorf("%w: 只读查看家长仅可删除本人录入的健康记录", ErrForbidden)
			}
		}
		_, err := tx.Exec("DELETE FROM health_records WHERE id = ? AND family_id = ?", recordID, familyID)
		return err
	})
}

func (s *Store) GetHealthPhoto(familyID, viewerRole, viewerID, recordID string) (string, []byte, error) {
	var raw, memberType, memberID, recByType, recByID string
	var priv int
	err := s.db.WithLock(func(tx *Tx) error {
		return tx.QueryRow(
			"SELECT photo_data, member_type, member_id, private_only, recorded_by_type, recorded_by_id FROM health_records WHERE id = ? AND family_id = ?",
			func(r SQLiteRow) error {
				raw = r.String(0)
				memberType = r.String(1)
				memberID = r.String(2)
				priv = r.Int(3)
				recByType = r.String(4)
				recByID = r.String(5)
				return nil
			}, recordID, familyID,
		)
	})
	if err != nil || strings.TrimSpace(raw) == "" {
		return "", nil, ErrNotFound
	}
	if viewerRole == "child" && (memberType != "child" || memberID != viewerID) {
		return "", nil, ErrForbidden
	}
	if priv != 0 && !(viewerRole == recByType && viewerID == recByID) {
		return "", nil, ErrForbidden
	}
	return parseDataURLImage(raw)
}
