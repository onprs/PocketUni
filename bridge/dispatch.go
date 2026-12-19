package bridge

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	pocketuni "github.com/onprs/PocketUni"
	"github.com/onprs/PocketUni/grab"
)

// SupportedMethods 返回桥接总线支持的全部同步与纯计算方法名（升序）。
func SupportedMethods() []string {
	methods := []string{
		"meta.info",
		"bridge.cancel",
		"session.get",
		"session.set",
		"session.clear",
		"session.restore",
		"session.save",
		"clock.offset",
		"clock.set_offset",
		"clock.sync",
		"clock.calibrate",
		"sign.generate",
		"sign.verify",
		"materials.prepare",
		"time.parse",
		"time.estimate_offset",
		"grab.is_retryable",
		"school.list",
		"school.find",
		"school.resolve",
		"school.info",
		"school.modules",
		"school.module_enabled",
		"auth.login",
		"auth.logout",
		"user.current",
		"user.home_stats",
		"system.time",
		"activity.list",
		"activity.filters",
		"activity.get",
		"activity.basic",
		"activity.materials",
		"activity.submit_material",
		"activity.join_raw",
		"activity.join",
		"activity.cancel",
		"activity.cancel_apply",
		"activity.collect",
		"activity.uncollect",
		"activity.collected",
		"activity.my",
		"activity.managed",
		"activity.can_sign",
		"activity.todo_home",
		"activity.todo_sign_in",
		"activity.todo_sign_out",
		"activity.news",
		"activity.members",
		"activity.evaluates",
		"activity.submit_evaluate",
		"credit.overview",
		"credit.activity_modules",
		"credit.apply_modules",
		"credit.activities",
		"credit.applies",
		"raw.request",
		"grab.start",
		"grab.stop",
		"grab.poll",
		"grab.list",
	}
	sort.Strings(methods)
	return methods
}

// SupportedJobMethods 返回支持的托管后台任务方法名。
func SupportedJobMethods() []string {
	return []string{"grab.run"}
}

func (e *Engine) dispatch(ctx context.Context, method string, payload []byte) (any, error) {
	c := e.client
	switch method {
	case "meta.info":
		return map[string]any{
			"api_version":   APIVersion,
			"abi_version":   ABIVersion,
			"sdk_version":   pocketuni.Version,
			"build_version": BuildVersion,
			"methods":       SupportedMethods(),
			"job_methods":   SupportedJobMethods(),
		}, nil

	// 会话管理
	case "session.get":
		s := c.Session()
		return map[string]any{
			"session":   s,
			"logged_in": s.Valid(),
			"expired":   s.Expired(c.Now()),
		}, nil
	case "session.set":
		var p pocketuni.Session
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		c.SetSessionState(p)
		return c.Session(), nil
	case "session.clear":
		c.ClearSession()
		return map[string]any{"cleared": true}, nil
	case "session.restore":
		loaded, err := c.RestoreSession(ctx)
		if err != nil {
			return nil, err
		}
		return map[string]any{"loaded": loaded, "session": c.Session()}, nil
	case "session.save":
		if err := c.SaveSession(ctx); err != nil {
			return nil, err
		}
		return map[string]any{"saved": true}, nil

	// 时钟偏移校准
	case "clock.offset":
		return map[string]any{
			"offset_ms": c.ClockOffset().Milliseconds(),
			"now_unix":  c.Now().Unix(),
		}, nil
	case "clock.set_offset":
		var p struct {
			OffsetMS int64 `json:"offset_ms"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		c.SetClockOffset(time.Duration(p.OffsetMS) * time.Millisecond)
		return map[string]any{"offset_ms": c.ClockOffset().Milliseconds()}, nil
	case "clock.sync":
		offset, err := c.SyncServerTime(ctx)
		if err != nil {
			return nil, err
		}
		return map[string]any{"offset_ms": offset.Milliseconds()}, nil
	case "clock.calibrate":
		offset, err := c.CalibrateTime(ctx)
		if err != nil {
			return nil, err
		}
		return map[string]any{"offset_ms": offset.Milliseconds()}, nil

	// 纯离线计算原语（WASM / FFI / 跨语言测试共用）
	case "sign.generate":
		var p struct {
			Echo      string `json:"echo"`
			Timestamp *int64 `json:"timestamp"`
			IVHex     string `json:"iv_hex"`
			KeyHex    string `json:"key_hex"`
			Client    string `json:"client"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		signer := pocketuni.NewSigner()
		signer.Now = c.Now
		if len(e.signKey) > 0 {
			signer.Key = append([]byte(nil), e.signKey...)
		}
		if e.signClient != "" {
			signer.Client = e.signClient
		}
		if strings.TrimSpace(p.Client) != "" {
			signer.Client = strings.TrimSpace(p.Client)
		}
		if strings.TrimSpace(p.KeyHex) != "" {
			key, err := hex.DecodeString(strings.TrimSpace(p.KeyHex))
			if err != nil {
				return nil, NewError(pocketuni.CodeInvalidRequest, "key_hex 无效: "+err.Error(), http.StatusBadRequest, false)
			}
			signer.Key = key
		}
		if p.Echo != "" || p.Timestamp != nil || p.IVHex != "" {
			if p.Echo == "" || p.Timestamp == nil || p.IVHex == "" {
				return nil, NewError(pocketuni.CodeInvalidRequest, "确定性签名须同时提供 echo、timestamp 与 iv_hex", http.StatusBadRequest, false)
			}
			iv, err := hex.DecodeString(strings.TrimSpace(p.IVHex))
			if err != nil {
				return nil, NewError(pocketuni.CodeInvalidRequest, "iv_hex 无效: "+err.Error(), http.StatusBadRequest, false)
			}
			sig, err := signer.SignWithParams(p.Echo, *p.Timestamp, iv)
			if err != nil {
				return nil, NewError(pocketuni.CodeInvalidRequest, err.Error(), http.StatusBadRequest, false)
			}
			return map[string]any{"sign": sig}, nil
		}
		sig, err := signer.Sign()
		if err != nil {
			return nil, NewError(pocketuni.CodeInvalidRequest, err.Error(), http.StatusBadRequest, false)
		}
		return map[string]any{"sign": sig}, nil

	case "sign.verify":
		var p struct {
			Sign   string `json:"sign"`
			KeyHex string `json:"key_hex"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		var key []byte
		if len(e.signKey) > 0 {
			key = append([]byte(nil), e.signKey...)
		}
		if strings.TrimSpace(p.KeyHex) != "" {
			var err error
			key, err = hex.DecodeString(strings.TrimSpace(p.KeyHex))
			if err != nil {
				return nil, NewError(pocketuni.CodeInvalidRequest, "key_hex 无效: "+err.Error(), http.StatusBadRequest, false)
			}
		}
		res, err := pocketuni.DecryptSign(p.Sign, key)
		if err != nil {
			return nil, NewError(pocketuni.CodeInvalidRequest, err.Error(), http.StatusBadRequest, false)
		}
		return res, nil

	case "materials.prepare":
		var p struct {
			Fields  []pocketuni.JoinMaterialField `json:"fields"`
			Answers []pocketuni.MaterialAnswer    `json:"answers"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		prepared, err := pocketuni.PrepareMaterialAnswers(p.Fields, p.Answers)
		if err != nil {
			return nil, NewError(pocketuni.CodeInvalidRequest, err.Error(), http.StatusBadRequest, false)
		}
		return map[string]any{"answers": prepared}, nil

	case "time.parse":
		var p struct {
			Value string `json:"value"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		t, err := pocketuni.ParsePlatformTime(p.Value, c.Location())
		if err != nil {
			return nil, NewError(pocketuni.CodeInvalidRequest, err.Error(), http.StatusBadRequest, false)
		}
		return map[string]any{
			"unix_seconds": t.Unix(),
			"rfc3339":      t.Format(time.RFC3339),
		}, nil

	case "time.estimate_offset":
		var p struct {
			RequestStartUnixMS     int64 `json:"request_start_unix_ms"`
			RequestEndUnixMS       int64 `json:"request_end_unix_ms"`
			ServerTimestampSeconds int64 `json:"server_timestamp_seconds"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		d := pocketuni.EstimateClockOffset(time.UnixMilli(p.RequestStartUnixMS), time.UnixMilli(p.RequestEndUnixMS), p.ServerTimestampSeconds)
		return map[string]any{"offset_ms": d.Milliseconds()}, nil

	case "grab.is_retryable":
		var p struct {
			Kind       string `json:"kind"`
			Code       int    `json:"code"`
			HTTPStatus int    `json:"http_status"`
			Message    string `json:"message"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		var errVal error
		switch p.Kind {
		case "api":
			errVal = &pocketuni.APIError{Code: p.Code, HTTPStatus: p.HTTPStatus, Message: p.Message}
		case "timeout":
			errVal = context.DeadlineExceeded
		case "canceled":
			errVal = context.Canceled
		case "error_text":
			errVal = errors.New(p.Message)
		default:
			return nil, NewError(pocketuni.CodeInvalidRequest, "不支持的 kind: "+p.Kind, http.StatusBadRequest, false)
		}
		return map[string]any{"retryable": grab.IsRetryableError(errVal)}, nil

	// 认证、学校与系统
	case "school.list":
		list, err := c.ListSchools(ctx)
		if err != nil {
			return nil, err
		}
		return map[string]any{"list": list}, nil
	case "school.find":
		var p struct {
			Keyword string `json:"keyword"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		list, err := c.FindSchools(ctx, p.Keyword)
		if err != nil {
			return nil, err
		}
		return map[string]any{"list": list}, nil
	case "school.resolve":
		var p struct {
			Name string `json:"name"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		school, err := c.ResolveSchool(ctx, p.Name)
		if err != nil {
			return nil, err
		}
		return school, nil
	case "school.info":
		return c.GetSchoolInfo(ctx)
	case "school.modules":
		list, err := c.ListSchoolModules(ctx)
		if err != nil {
			return nil, err
		}
		return map[string]any{"list": list}, nil
	case "school.module_enabled":
		var p struct {
			Short string `json:"short"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		enabled, err := c.IsModuleEnabled(ctx, p.Short)
		if err != nil {
			return nil, err
		}
		return map[string]any{"short": p.Short, "enabled": enabled}, nil
	case "auth.login":
		var req pocketuni.LoginRequest
		if err := decodePayload(payload, &req); err != nil {
			return nil, err
		}
		return c.Login(ctx, req)
	case "auth.logout":
		if err := c.Logout(ctx); err != nil {
			return nil, err
		}
		return map[string]any{"logged_out": true}, nil
	case "user.current":
		return c.CurrentUser(ctx)
	case "user.home_stats":
		return c.GetUserHomeStats(ctx)
	case "system.time":
		t, err := c.ServerTime(ctx)
		if err != nil {
			return nil, err
		}
		return map[string]any{"timestamp": t.Unix(), "rfc3339": t.UTC().Format(time.RFC3339)}, nil

	// 活动接口
	case "activity.list":
		var q pocketuni.ActivityListQuery
		if err := decodePayload(payload, &q); err != nil {
			return nil, err
		}
		return c.ListActivities(ctx, q)
	case "activity.filters":
		var p struct {
			PUType int `json:"puType"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		list, err := c.GetActivityFilters(ctx, p.PUType)
		if err != nil {
			return nil, err
		}
		return map[string]any{"list": list}, nil
	case "activity.get":
		var p struct {
			ActivityID int64 `json:"activityId"`
			ID         int64 `json:"id"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		id, err := requirePositiveID(p.ActivityID, p.ID)
		if err != nil {
			return nil, err
		}
		return c.GetActivity(ctx, id)
	case "activity.basic":
		var p struct {
			ActivityID int64 `json:"activityId"`
			ID         int64 `json:"id"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		id, err := requirePositiveID(p.ActivityID, p.ID)
		if err != nil {
			return nil, err
		}
		return c.GetActivityBasic(ctx, id)
	case "activity.materials":
		var p struct {
			ActivityID int64 `json:"activityId"`
			ID         int64 `json:"id"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		id, err := requirePositiveID(p.ActivityID, p.ID)
		if err != nil {
			return nil, err
		}
		list, err := c.GetJoinMaterials(ctx, id)
		if err != nil {
			return nil, err
		}
		return map[string]any{"list": list}, nil
	case "activity.submit_material":
		var p struct {
			ActivityID int64                      `json:"activityId"`
			ID         int64                      `json:"id"`
			Answers    []pocketuni.MaterialAnswer `json:"answers"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		id, err := requirePositiveID(p.ActivityID, p.ID)
		if err != nil {
			return nil, err
		}
		return c.SubmitJoinMaterial(ctx, id, p.Answers)
	case "activity.join_raw":
		var p struct {
			ActivityID int64 `json:"activityId"`
			ID         int64 `json:"id"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		id, err := requirePositiveID(p.ActivityID, p.ID)
		if err != nil {
			return nil, err
		}
		return c.JoinRaw(ctx, id)
	case "activity.join":
		var p struct {
			ActivityID int64                      `json:"activityId"`
			ID         int64                      `json:"id"`
			Answers    []pocketuni.MaterialAnswer `json:"answers"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		id, err := requirePositiveID(p.ActivityID, p.ID)
		if err != nil {
			return nil, err
		}
		return c.JoinActivity(ctx, id, p.Answers...)
	case "activity.cancel":
		var p struct {
			ActivityID int64 `json:"activityId"`
			ID         int64 `json:"id"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		id, err := requirePositiveID(p.ActivityID, p.ID)
		if err != nil {
			return nil, err
		}
		return c.CancelJoin(ctx, id)
	case "activity.cancel_apply":
		var p struct {
			ActivityID int64  `json:"activityId"`
			ID         int64  `json:"id"`
			Reason     string `json:"reason"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		id, err := requirePositiveID(p.ActivityID, p.ID)
		if err != nil {
			return nil, err
		}
		return c.CancelJoinApplication(ctx, id, p.Reason)
	case "activity.collect":
		var p struct {
			ActivityID int64 `json:"activityId"`
			ID         int64 `json:"id"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		id, err := requirePositiveID(p.ActivityID, p.ID)
		if err != nil {
			return nil, err
		}
		return c.CollectActivity(ctx, id)
	case "activity.uncollect":
		var p struct {
			ActivityID int64 `json:"activityId"`
			ID         int64 `json:"id"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		id, err := requirePositiveID(p.ActivityID, p.ID)
		if err != nil {
			return nil, err
		}
		return c.UncollectActivity(ctx, id)
	case "activity.collected":
		var p struct {
			Page  int `json:"page"`
			Limit int `json:"limit"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		return c.ListCollectedActivities(ctx, p.Page, p.Limit)
	case "activity.my":
		var p struct {
			Page  int `json:"page"`
			Limit int `json:"limit"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		return c.ListMyActivities(ctx, p.Page, p.Limit)
	case "activity.managed":
		var p struct {
			Page  int `json:"page"`
			Limit int `json:"limit"`
			Type  int `json:"type"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		return c.ListMyManagedActivities(ctx, p.Page, p.Limit, p.Type)
	case "activity.can_sign":
		list, err := c.ListCanSignActivities(ctx)
		if err != nil {
			return nil, err
		}
		return map[string]any{"list": list}, nil
	case "activity.todo_home":
		return c.GetTodoHome(ctx)
	case "activity.todo_sign_in":
		var p struct {
			Page  int `json:"page"`
			Limit int `json:"limit"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		return c.ListSignInTodo(ctx, p.Page, p.Limit)
	case "activity.todo_sign_out":
		var p struct {
			Page  int `json:"page"`
			Limit int `json:"limit"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		return c.ListSignOutTodo(ctx, p.Page, p.Limit)
	case "activity.news":
		var p struct {
			ActivityID int64 `json:"activityId"`
			ID         int64 `json:"id"`
			Page       int   `json:"page"`
			Limit      int   `json:"limit"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		id, err := requirePositiveID(p.ActivityID, p.ID)
		if err != nil {
			return nil, err
		}
		return c.ListActivityNews(ctx, id, p.Page, p.Limit)
	case "activity.members":
		var p struct {
			ActivityID int64 `json:"activityId"`
			ID         int64 `json:"id"`
			Page       int   `json:"page"`
			Limit      int   `json:"limit"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		id, err := requirePositiveID(p.ActivityID, p.ID)
		if err != nil {
			return nil, err
		}
		return c.ListActivityMembers(ctx, id, p.Page, p.Limit)
	case "activity.evaluates":
		var p struct {
			ActivityID int64 `json:"activityId"`
			ID         int64 `json:"id"`
			Page       int   `json:"page"`
			Limit      int   `json:"limit"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		id, err := requirePositiveID(p.ActivityID, p.ID)
		if err != nil {
			return nil, err
		}
		return c.ListActivityEvaluates(ctx, id, p.Page, p.Limit)
	case "activity.submit_evaluate":
		var req pocketuni.ActivityEvaluateRequest
		if err := decodePayload(payload, &req); err != nil {
			return nil, err
		}
		return c.SubmitActivityEvaluate(ctx, req)

	// 学分接口
	case "credit.overview":
		var filter pocketuni.CreditFilter
		if err := decodePayload(payload, &filter); err != nil {
			return nil, err
		}
		return c.GetCreditOverview(ctx, filter)
	case "credit.activity_modules":
		var filter pocketuni.CreditFilter
		if err := decodePayload(payload, &filter); err != nil {
			return nil, err
		}
		return c.GetCreditActivityModules(ctx, filter.PUType, filter.Year)
	case "credit.apply_modules":
		var filter pocketuni.CreditFilter
		if err := decodePayload(payload, &filter); err != nil {
			return nil, err
		}
		return c.GetCreditApplyModules(ctx, filter.PUType, filter.Year)
	case "credit.activities":
		var q pocketuni.CreditHistoryQuery
		if err := decodePayload(payload, &q); err != nil {
			return nil, err
		}
		return c.ListCreditActivities(ctx, q)
	case "credit.applies":
		var q pocketuni.CreditHistoryQuery
		if err := decodePayload(payload, &q); err != nil {
			return nil, err
		}
		return c.ListCreditApplies(ctx, q)

	// 扩展原始接口
	case "raw.request":
		var req pocketuni.RawRequest
		if err := decodePayload(payload, &req); err != nil {
			return nil, err
		}
		data, err := c.Raw(ctx, req)
		if err != nil {
			return nil, err
		}
		return map[string]any{"data": data}, nil

	// 托管后台抢活动任务控制
	case "grab.start":
		return e.startGrabJob(payload)
	case "grab.stop":
		var p struct {
			JobID string `json:"job_id"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		return e.stopJob(p.JobID)
	case "grab.poll":
		var p struct {
			JobID    string `json:"job_id"`
			AfterSeq int64  `json:"after_seq"`
			WaitMS   int64  `json:"wait_ms"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return nil, err
		}
		return e.pollJob(ctx, p.JobID, p.AfterSeq, p.WaitMS)
	case "grab.list":
		return map[string]any{"jobs": e.listJobs()}, nil

	default:
		return nil, NewError(pocketuni.CodeUnknownMethod, "未知桥接方法: "+method, http.StatusNotFound, false).
			WithDetails(map[string]any{"method": method})
	}
}

func requirePositiveID(values ...int64) (int64, error) {
	for _, v := range values {
		if v > 0 {
			return v, nil
		}
	}
	return 0, NewError(pocketuni.CodeInvalidRequest, "activityId 必须为正整数", http.StatusBadRequest, false)
}
