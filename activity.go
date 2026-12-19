package pocketuni

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// PageInfo 表示分页信息。Count 是记录数，Total 是总页数。
type PageInfo struct {
	Count int `json:"count"`
	Total int `json:"total"`
	Page  int `json:"page"`
	Limit int `json:"limit"`
}

// ActivityListQuery 是活动列表筛选参数。
type ActivityListQuery struct {
	Page          int            `json:"page,omitempty"`
	Limit         int            `json:"limit,omitempty"`
	Sort          int            `json:"sort,omitempty"`
	Title         string         `json:"title,omitempty"`
	PUType        *int           `json:"puType,omitempty"`
	Status        int            `json:"status,omitempty"`
	Categorys     []int64        `json:"categorys,omitempty"`
	SubCategoryID []int64        `json:"subCategoryId,omitempty"`
	Cids          []int64        `json:"cids,omitempty"`
	Oids          []int64        `json:"oids,omitempty"`
	Tids          []int64        `json:"tids,omitempty"`
	AllowYears    []int64        `json:"allowYears,omitempty"`
	AllowTribes   []int64        `json:"allowTribes,omitempty"`
	IsAudit       []int          `json:"isAudit,omitempty"`
	Jx            []int          `json:"jx,omitempty"`
	JxModule      []int          `json:"jxModule,omitempty"`
	Extra         map[string]any `json:"extra,omitempty"`
}

func (q ActivityListQuery) payload() map[string]any {
	page := q.Page
	if page <= 0 {
		page = 1
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 10
	}
	payload := map[string]any{
		"page":  page,
		"limit": limit,
		"sort":  q.Sort,
	}
	if q.Title != "" {
		payload["title"] = q.Title
	}
	if q.PUType != nil {
		payload["puType"] = *q.PUType
	}
	if q.Status != 0 {
		payload["status"] = q.Status
	}
	if len(q.Categorys) > 0 {
		payload["categorys"] = q.Categorys
	}
	if len(q.SubCategoryID) > 0 {
		payload["subCategoryId"] = q.SubCategoryID
	}
	if len(q.Cids) > 0 {
		payload["cids"] = q.Cids
	}
	if len(q.Oids) > 0 {
		payload["oids"] = q.Oids
	}
	if len(q.Tids) > 0 {
		payload["tids"] = q.Tids
	}
	if len(q.AllowYears) > 0 {
		payload["allowYears"] = q.AllowYears
	}
	if len(q.AllowTribes) > 0 {
		payload["allowTribes"] = q.AllowTribes
	}
	if len(q.IsAudit) > 0 {
		payload["isAudit"] = q.IsAudit
	}
	if len(q.Jx) > 0 {
		payload["jx"] = q.Jx
	}
	if len(q.JxModule) > 0 {
		payload["jxModule"] = q.JxModule
	}
	for k, v := range q.Extra {
		payload[k] = v
	}
	return payload
}

// ActivityListItem 表示活动列表项。
type ActivityListItem struct {
	ID             int64   `json:"id"`
	Name           string  `json:"name"`
	Logo           string  `json:"logo"`
	Credit         float64 `json:"credit"`
	PUAmount       float64 `json:"puAmount"`
	AllowUserCount int     `json:"allowUserCount"`
	StartTime      string  `json:"startTime"`
	StartTimeValue string  `json:"startTimeValue"`
	EndTime        string  `json:"endTime"`
	StatusName     string  `json:"statusName"`
	AllowJoinCount int     `json:"allowJoinCount"`
	JoinType       int     `json:"joinType"`
	JoinStartTime  string  `json:"joinStartTime"`
	WorkUpload     int     `json:"work_upload"`
	SignType       int     `json:"signType"`
	PUType         int     `json:"puType"`
	JoinUserCount  int     `json:"joinUserCount"`
	HubID          int64   `json:"hubId"`
	Star           float64 `json:"star"`
}

// ActivityListResult 表示活动列表响应。
type ActivityListResult struct {
	PageInfo PageInfo           `json:"pageInfo"`
	List     []ActivityListItem `json:"list"`
}

// ListActivities 查询活动列表。
func (c *Client) ListActivities(ctx context.Context, query ActivityListQuery) (*ActivityListResult, error) {
	env, err := c.do(ctx, http.MethodPost, "/apis/activity/list", nil, query.payload(), requestOptions{})
	if err != nil {
		return nil, err
	}
	var result ActivityListResult
	if err := decodeData(env, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// ActivityFilterGroup 表示活动筛选分组。
type ActivityFilterGroup struct {
	Key      string                 `json:"key"`
	Key2     string                 `json:"key2"`
	Name     string                 `json:"name"`
	InfoList []ActivityFilterOption `json:"infoList"`
}

// ActivityFilterOption 表示筛选选项。
type ActivityFilterOption struct {
	ID       int64                  `json:"id"`
	Name     string                 `json:"name"`
	CID      int64                  `json:"cid"`
	OID      int64                  `json:"oid"`
	Type     int                    `json:"type"`
	Type2    int                    `json:"type2"`
	Type3    int                    `json:"type3"`
	Type4    int                    `json:"type4"`
	InfoList []ActivityFilterOption `json:"infoList"`
}

// GetActivityFilters 获取活动筛选字典。
func (c *Client) GetActivityFilters(ctx context.Context, puType int) ([]ActivityFilterGroup, error) {
	env, err := c.do(ctx, http.MethodPost, "/apis/mapping/data", nil, map[string]any{
		"key":    "eventFilter",
		"puType": puType,
	}, requestOptions{})
	if err != nil {
		return nil, err
	}
	var data struct {
		List []ActivityFilterGroup `json:"list"`
	}
	if err := decodeData(env, &data); err != nil {
		return nil, err
	}
	return data.List, nil
}

// ActivityOrg 表示院系或组织。
type ActivityOrg struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// ActivityOption 表示通用选项。
type ActivityOption struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// ActivityAttachment 表示活动附件。
type ActivityAttachment struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
}

// ActivityBaseInfo 表示活动详情的基础信息。
type ActivityBaseInfo struct {
	TribeType         int                        `json:"tribeType"`
	TribeName         string                     `json:"tribeName"`
	TribeAttr         int                        `json:"tribeAttr"`
	Name              string                     `json:"name"`
	Logo              string                     `json:"logo"`
	CreatorName       string                     `json:"creatorName"`
	CreatorUID        int64                      `json:"creatorUID"`
	StatusName        string                     `json:"statusName"`
	CategoryID        int64                      `json:"categoryId"`
	CategoryName      string                     `json:"categoryName"`
	SubCategoryID     int64                      `json:"subCategoryId"`
	LevelID           int64                      `json:"levelId"`
	LevelName         string                     `json:"levelName"`
	Credit            float64                    `json:"credit"`
	PUAmount          float64                    `json:"puAmount"`
	JoinStartTime     string                     `json:"joinStartTime"`
	JoinEndTime       string                     `json:"joinEndTime"`
	StartTime         string                     `json:"startTime"`
	EndTime           string                     `json:"endTime"`
	Address           string                     `json:"address"`
	AllowUserCount    int                        `json:"allowUserCount"`
	JoinUserCount     int                        `json:"joinUserCount"`
	SignInUserCount   int                        `json:"signInUserCount"`
	SignOutUserCount  int                        `json:"signOutUserCount"`
	Description       string                     `json:"description"`
	JoinType          int                        `json:"joinType"`
	SignType          int                        `json:"signType"`
	SignPlace         string                     `json:"signPlace"`
	SignLong          string                     `json:"signLong"`
	SignLat           string                     `json:"signLat"`
	SignRadius        int                        `json:"signRadius"`
	NeedSignOut       int                        `json:"needSignOut"`
	AllowUserType     int                        `json:"allowUserType"`
	Contact           string                     `json:"contact"`
	ContactPhone      string                     `json:"contactPhone"`
	SignStartTime     string                     `json:"signStartTime"`
	SignOutStartTime  string                     `json:"signOutStartTime"`
	WorkUpload        int                        `json:"workUpload"`
	CanVote           int                        `json:"canVote"`
	PUType            int                        `json:"puType"`
	Status            int                        `json:"status"`
	AttachName        string                     `json:"attachName"`
	UID               int64                      `json:"uid"`
	TID               int64                      `json:"tid"`
	Is54              int                        `json:"is54"`
	IsZyfwActivity    int                        `json:"isZyfwActivity"`
	MaxMinutes        int                        `json:"maxMinutes"`
	ZyfwCert          int                        `json:"zyfwCert"`
	HubID             int64                      `json:"hubId"`
	HubName           string                     `json:"hubName"`
	AttachTitle       string                     `json:"attachTitle"`
	Attaches          []ActivityAttachment       `json:"attaches"`
	JoinCountType     int                        `json:"joinCountType"`
	ATime             int64                      `json:"aTime"`
	Star              float64                    `json:"star"`
	CanSignInTime     int                        `json:"canSignInTime"`
	CanSignOutTime    int                        `json:"canSignOutTime"`
	CanCancelJoinTime int                        `json:"canCancelJoinTime"`
	IsSz              int                        `json:"isSz"`
	ZyfwPlace         string                     `json:"zyfwPlace"`
	HMName            string                     `json:"hmName"`
	YmName            string                     `json:"ymName"`
	MultiSign         int                        `json:"multiSign"`
	MultiSignOkCount  int                        `json:"multiSignOkCount"`
	HasMultiSign      int                        `json:"hasMultiSign"`
	Raw               map[string]json.RawMessage `json:"-"`
}

// UnmarshalJSON 实现反序列化并保留原始字段。
func (b *ActivityBaseInfo) UnmarshalJSON(data []byte) error {
	type alias ActivityBaseInfo
	var value alias
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	*b = ActivityBaseInfo(value)
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err == nil {
		b.Raw = raw
	}
	return nil
}

// ActivityUserStatus 表示当前用户的报名与签到状态。
type ActivityUserStatus struct {
	HasJoin    IntBool `json:"hasJoin"`
	HasSignIn  IntBool `json:"hasSignIn"`
	HasSignOut IntBool `json:"hasSignOut"`
	HasFinish  IntBool `json:"hasFinish"`
	HasXinde   IntBool `json:"hasXinde"`
	HasMidSign IntBool `json:"hasMidSign"`
}

// ActivityButton 表示活动页按钮。
type ActivityButton struct {
	Name  string `json:"name"`
	Event string `json:"event"`
}

// ActivityJoinStatus 表示报名状态提示。
type ActivityJoinStatus struct {
	Name       string  `json:"name"`
	CancelName string  `json:"cancelName"`
	RuleName   string  `json:"ruleName"`
	JoinStatus IntBool `json:"joinStatus"`
}

// ActivityWorkButton 表示活动心得按钮。
type ActivityWorkButton struct {
	Name   string          `json:"name"`
	URL    string          `json:"url"`
	Status json.RawMessage `json:"status"`
	Reason string          `json:"reason"`
	Event  json.RawMessage `json:"event"`
}

// ActivityVoteConfig 表示活动投票配置。
type ActivityVoteConfig struct {
	Status          int     `json:"status"`
	AllowMultiVotes IntBool `json:"allowMultiVotes"`
	PlayerCanVote   IntBool `json:"playerCanVote"`
	VoteLimit       int     `json:"voteLimit"`
	VoteType        int     `json:"voteType"`
	PlayerCanJoin   IntBool `json:"playerCanJoin"`
	IsMember        IntBool `json:"isMember"`
	AllTicket       IntBool `json:"allTicket"`
	StartTime       string  `json:"startTime"`
	EndTime         string  `json:"endTime"`
}

// ActivityEvaluateInfo 表示活动评价概况。
type ActivityEvaluateInfo struct {
	AverageStar float64         `json:"averageStar"`
	Praise      json.RawMessage `json:"praise"`
}

// ActivityDetail 表示活动详情响应。
type ActivityDetail struct {
	BaseInfo         ActivityBaseInfo     `json:"baseInfo"`
	UserStatus       ActivityUserStatus   `json:"userStatus"`
	EvaluateInfo     ActivityEvaluateInfo `json:"evaluateInfo"`
	ButtonInfo       []ActivityButton     `json:"buttonInfo"`
	JoinInfo         ActivityButton       `json:"joinInfo"`
	NewsInfo         json.RawMessage      `json:"newsInfo"`
	VoteConfig       ActivityVoteConfig   `json:"voteConfig"`
	IsCreator        IntBool              `json:"iscreator"`
	WorkButton       ActivityWorkButton   `json:"workButton"`
	PUType           int                  `json:"puType"`
	JoinStatus       ActivityJoinStatus   `json:"joinStatus"`
	CreditTip        int                  `json:"creditTip"`
	CreditTipContent string               `json:"creditTipContent"`
	MidWaySign       bool                 `json:"midWaySign"`
	MidWaySignInfo   json.RawMessage      `json:"midWaySignInfo"`
	College          *ActivityOrg         `json:"college"`
	Org              *ActivityOrg         `json:"org"`
}

// GetActivity 获取活动详情。
func (c *Client) GetActivity(ctx context.Context, activityID int64) (*ActivityDetail, error) {
	env, err := c.do(ctx, http.MethodPost, "/apis/activity/info", nil, map[string]any{"id": activityID}, requestOptions{})
	if err != nil {
		return nil, err
	}
	var detail ActivityDetail
	if err := decodeData(env, &detail); err != nil {
		return nil, err
	}
	return &detail, nil
}

// ActivityBasicInfo 表示活动基础信息。
type ActivityBasicInfo struct {
	ID             int64                      `json:"id"`
	Name           string                     `json:"name"`
	Status         int                        `json:"status"`
	ActivityStatus int                        `json:"activityStatus"`
	JoinType       int                        `json:"joinType"`
	SignType       int                        `json:"signType"`
	AllowUserCount int                        `json:"allowUserCount"`
	JoinUserCount  int                        `json:"joinUserCount"`
	StartTime      string                     `json:"startTime"`
	EndTime        string                     `json:"endTime"`
	JoinStartTime  string                     `json:"joinStartTime"`
	JoinEndTime    string                     `json:"joinEndTime"`
	College        *ActivityOrg               `json:"college"`
	Org            *ActivityOrg               `json:"org"`
	HMName         string                     `json:"hmName"`
	MatchDetail    json.RawMessage            `json:"matchDetail"`
	MultiSign      int                        `json:"multiSign"`
	Raw            map[string]json.RawMessage `json:"-"`
}

// UnmarshalJSON 实现反序列化并保留原始字段。
func (b *ActivityBasicInfo) UnmarshalJSON(data []byte) error {
	type alias ActivityBasicInfo
	var value alias
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	*b = ActivityBasicInfo(value)
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err == nil {
		b.Raw = raw
	}
	return nil
}

// GetActivityBasic 获取活动基础信息。
func (c *Client) GetActivityBasic(ctx context.Context, activityID int64) (*ActivityBasicInfo, error) {
	env, err := c.do(ctx, http.MethodGet, "/activity/basic/info/"+strconv.FormatInt(activityID, 10), nil, nil, requestOptions{})
	if err != nil {
		return nil, err
	}
	var info ActivityBasicInfo
	if err := decodeData(env, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

// JoinMaterialField 表示报名材料字段。
type JoinMaterialField struct {
	ID    int64   `json:"id"`
	Title string  `json:"title"`
	Desc  string  `json:"desc"`
	Type  int     `json:"type"`
	Must  IntBool `json:"must"`
}

// MaterialAttachment 表示报名材料附件引用。
type MaterialAttachment struct {
	URL string `json:"url"`
	ID  any    `json:"id"`
}

// MaterialAnswer 表示一项报名材料答案。
type MaterialAnswer struct {
	Mid     int64                `json:"mid"`
	TextVal string               `json:"textVal"`
	Attach  []MaterialAttachment `json:"attach"`
}

// GetJoinMaterials 获取活动报名材料字段列表。
func (c *Client) GetJoinMaterials(ctx context.Context, activityID int64) ([]JoinMaterialField, error) {
	env, err := c.do(ctx, http.MethodPost, "/activity/join-material/info", nil, map[string]any{
		"activityId": activityID,
	}, requestOptions{})
	if err != nil {
		return nil, err
	}
	var data struct {
		List []JoinMaterialField `json:"list"`
	}
	if err := decodeData(env, &data); err != nil {
		return nil, err
	}
	return data.List, nil
}

// PrepareMaterialAnswers 校验必填项并补齐非必填报名材料字段，返回可直接提交的答案列表。
func PrepareMaterialAnswers(fields []JoinMaterialField, answers []MaterialAnswer) ([]MaterialAnswer, error) {
	if len(fields) == 0 {
		return nil, nil
	}
	provided := make(map[int64]MaterialAnswer, len(answers))
	for _, answer := range answers {
		provided[answer.Mid] = answer
	}
	prepared := make([]MaterialAnswer, 0, len(fields))
	for _, field := range fields {
		answer, ok := provided[field.ID]
		if !ok {
			answer = MaterialAnswer{Mid: field.ID}
		}
		if answer.Mid == 0 {
			answer.Mid = field.ID
		}
		if answer.Attach == nil {
			answer.Attach = []MaterialAttachment{}
		}
		if field.Must != 0 {
			missing := false
			if field.Type == 3 {
				missing = len(answer.Attach) == 0
			} else {
				missing = strings.TrimSpace(answer.TextVal) == ""
			}
			if missing {
				title := field.Title
				if title == "" {
					title = strconv.FormatInt(field.ID, 10)
				}
				return nil, fmt.Errorf("%w: 报名材料缺少必填项 %q", ErrInvalidArgument, title)
			}
		}
		prepared = append(prepared, answer)
	}
	return prepared, nil
}

// SubmitJoinMaterial 提交活动报名材料。
func (c *Client) SubmitJoinMaterial(ctx context.Context, activityID int64, answers []MaterialAnswer) (*OperationResult, error) {
	if answers == nil {
		answers = []MaterialAnswer{}
	}
	env, err := c.do(ctx, http.MethodPost, "/apis/activity/add-material", nil, map[string]any{
		"activityId": activityID,
		"userInfos":  answers,
	}, requestOptions{})
	if err != nil {
		return nil, err
	}
	return operationResult(env), nil
}

// JoinRaw 发送带 X-Sign 的报名请求，不检查报名材料。
func (c *Client) JoinRaw(ctx context.Context, activityID int64) (*OperationResult, error) {
	env, err := c.do(ctx, http.MethodPost, "/apis/activity/join", nil, map[string]any{
		"activityId": activityID,
	}, requestOptions{signed: true})
	if err != nil {
		return nil, err
	}
	return operationResult(env), nil
}

// JoinActivity 报名活动；若活动要求报名材料，需要传入对应答案。
func (c *Client) JoinActivity(ctx context.Context, activityID int64, answers ...MaterialAnswer) (*OperationResult, error) {
	fields, err := c.GetJoinMaterials(ctx, activityID)
	if err != nil {
		return nil, err
	}
	if len(fields) > 0 {
		if len(answers) == 0 {
			return nil, &MaterialsRequiredError{ActivityID: activityID, Fields: fields}
		}
		prepared, prepErr := PrepareMaterialAnswers(fields, answers)
		if prepErr != nil {
			return nil, prepErr
		}
		if _, err := c.SubmitJoinMaterial(ctx, activityID, prepared); err != nil {
			return nil, err
		}
	}
	return c.JoinRaw(ctx, activityID)
}

// CancelJoin 取消活动报名。
func (c *Client) CancelJoin(ctx context.Context, activityID int64) (*OperationResult, error) {
	env, err := c.do(ctx, http.MethodPost, "/apis/activity/cancel", nil, map[string]any{
		"activityId": activityID,
	}, requestOptions{})
	if err != nil {
		return nil, err
	}
	return operationResult(env), nil
}

// CancelJoinApplication 提交取消报名申请（学校启用 activity_exit_audit 时使用）。
func (c *Client) CancelJoinApplication(ctx context.Context, activityID int64, reason string) (*OperationResult, error) {
	env, err := c.do(ctx, http.MethodPost, "/apis/activity/cancel/apply", nil, map[string]any{
		"activityId": activityID,
		"reason":     reason,
	}, requestOptions{})
	if err != nil {
		return nil, err
	}
	return operationResult(env), nil
}

// CollectActivity 收藏活动。
func (c *Client) CollectActivity(ctx context.Context, activityID int64) (*OperationResult, error) {
	env, err := c.do(ctx, http.MethodPost, "/apis/activity/collect/add", nil, map[string]any{
		"activityId": activityID,
	}, requestOptions{})
	if err != nil {
		return nil, err
	}
	return operationResult(env), nil
}

// UncollectActivity 取消收藏活动。
func (c *Client) UncollectActivity(ctx context.Context, activityID int64) (*OperationResult, error) {
	env, err := c.do(ctx, http.MethodPost, "/apis/activity/collect/del", nil, map[string]any{
		"activityId": activityID,
	}, requestOptions{})
	if err != nil {
		return nil, err
	}
	return operationResult(env), nil
}

func pageValues(page, limit int) url.Values {
	if page <= 0 {
		page = 1
	}
	if limit <= 0 {
		limit = 10
	}
	return url.Values{
		"page":  {strconv.Itoa(page)},
		"limit": {strconv.Itoa(limit)},
	}
}

// ListCollectedActivities 获取收藏的活动列表。
func (c *Client) ListCollectedActivities(ctx context.Context, page, limit int) (*ActivityListResult, error) {
	env, err := c.do(ctx, http.MethodGet, "/apis/activity/collect/list", pageValues(page, limit), nil, requestOptions{})
	if err != nil {
		return nil, err
	}
	var result ActivityListResult
	if err := decodeData(env, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// MyActivity 表示“我的活动”列表项。
type MyActivity struct {
	ID              int64           `json:"id"`
	Name            string          `json:"name"`
	Logo            string          `json:"logo"`
	Address         string          `json:"address"`
	JoinStartTime   string          `json:"joinStartTime"`
	JoinEndTime     string          `json:"joinEndTime"`
	StartTime       string          `json:"startTime"`
	EndTime         string          `json:"endTime"`
	Status          int             `json:"status"`
	DeleteReason    string          `json:"deleteReason"`
	Credit          float64         `json:"credit"`
	PUAmount        float64         `json:"puAmount"`
	AllowUserCount  int             `json:"allowUserCount"`
	JoinUserCount   int             `json:"joinUserCount"`
	JoinRat         string          `json:"joinRat"`
	Praise          json.RawMessage `json:"praise"`
	Creater         string          `json:"creater"`
	CreatedAt       string          `json:"createdAt"`
	PUType          int             `json:"puType"`
	LeagueProjectID int64           `json:"leagueProjectId"`
	SignType        int             `json:"signType"`
	JoinStatus      int             `json:"joinStatus"`
	EvaluateID      int64           `json:"evaluateId"`
	Star            float64         `json:"star"`
	Content         string          `json:"content"`
	Pics            json.RawMessage `json:"pics"`
	CanDelEdit      IntBool         `json:"canDelEdit"`
	ActivityStar    float64         `json:"activityStar"`
	TribeType       int             `json:"tribeType"`
}

// MyActivityListResult 表示“我的活动”响应。
type MyActivityListResult struct {
	PageInfo PageInfo     `json:"pageInfo"`
	List     []MyActivity `json:"list"`
}

// ListMyActivities 获取我已报名的活动。
func (c *Client) ListMyActivities(ctx context.Context, page, limit int) (*MyActivityListResult, error) {
	if page <= 0 {
		page = 1
	}
	if limit <= 0 {
		limit = 10
	}
	env, err := c.do(ctx, http.MethodPost, "/apis/activity/myList/new", nil, map[string]any{
		"page":  page,
		"limit": limit,
	}, requestOptions{})
	if err != nil {
		return nil, err
	}
	var result MyActivityListResult
	if err := decodeData(env, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// ListMyManagedActivities 获取我发起的活动。
func (c *Client) ListMyManagedActivities(ctx context.Context, page, limit, eventType int) (*ActivityListResult, error) {
	if page <= 0 {
		page = 1
	}
	if limit <= 0 {
		limit = 10
	}
	env, err := c.do(ctx, http.MethodPost, "/apis/myManageEvent/list", nil, map[string]any{
		"page":  page,
		"limit": limit,
		"type":  eventType,
	}, requestOptions{})
	if err != nil {
		return nil, err
	}
	var result ActivityListResult
	if err := decodeData(env, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// ListCanSignActivities 获取当前可签到的活动。
func (c *Client) ListCanSignActivities(ctx context.Context) ([]ActivityListItem, error) {
	env, err := c.do(ctx, http.MethodGet, "/apis/activity/canSignList", nil, nil, requestOptions{})
	if err != nil {
		return nil, err
	}
	var data struct {
		List []ActivityListItem `json:"list"`
	}
	if err := decodeData(env, &data); err != nil {
		return nil, err
	}
	return data.List, nil
}

// TodoHome 表示待办首页统计。
type TodoHome struct {
	Event json.RawMessage `json:"event"`
	Apply json.RawMessage `json:"apply"`
	Tribe json.RawMessage `json:"tribe"`
	St    json.RawMessage `json:"st"`
}

// GetTodoHome 获取待办首页统计。
func (c *Client) GetTodoHome(ctx context.Context) (*TodoHome, error) {
	env, err := c.do(ctx, http.MethodPost, "/apis/todo/home", nil, map[string]any{}, requestOptions{})
	if err != nil {
		return nil, err
	}
	var home TodoHome
	if err := decodeData(env, &home); err != nil {
		return nil, err
	}
	return &home, nil
}

// ListSignInTodo 获取待签到活动。
func (c *Client) ListSignInTodo(ctx context.Context, page, limit int) (*ActivityListResult, error) {
	return c.listTodoActivities(ctx, "/apis/todo/signInTodo", page, limit)
}

// ListSignOutTodo 获取待签退活动。
func (c *Client) ListSignOutTodo(ctx context.Context, page, limit int) (*ActivityListResult, error) {
	return c.listTodoActivities(ctx, "/apis/todo/signOutTodo", page, limit)
}

func (c *Client) listTodoActivities(ctx context.Context, path string, page, limit int) (*ActivityListResult, error) {
	if page <= 0 {
		page = 1
	}
	if limit <= 0 {
		limit = 10
	}
	env, err := c.do(ctx, http.MethodPost, path, nil, map[string]any{
		"page":  page,
		"limit": limit,
	}, requestOptions{})
	if err != nil {
		return nil, err
	}
	var result ActivityListResult
	if err := decodeData(env, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// ActivityNotice 表示活动公告。
type ActivityNotice struct {
	ID        int64    `json:"id"`
	Title     string   `json:"title"`
	Content   string   `json:"content"`
	CreatedAt string   `json:"createdAt"`
	Pics      []string `json:"pics"`
}

// ActivityNoticeList 表示活动公告列表。
type ActivityNoticeList struct {
	PageInfo PageInfo         `json:"pageInfo"`
	List     []ActivityNotice `json:"list"`
}

// ListActivityNews 获取活动公告列表。
func (c *Client) ListActivityNews(ctx context.Context, activityID int64, page, limit int) (*ActivityNoticeList, error) {
	if page <= 0 {
		page = 1
	}
	if limit <= 0 {
		limit = 10
	}
	env, err := c.do(ctx, http.MethodPost, "/apis/activity/news/list", nil, map[string]any{
		"activityId": activityID,
		"page":       page,
		"limit":      limit,
	}, requestOptions{})
	if err != nil {
		return nil, err
	}
	var result ActivityNoticeList
	if err := decodeData(env, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// ActivityMember 表示活动成员。
type ActivityMember struct {
	ID               int64   `json:"id"`
	UID              int64   `json:"uid"`
	Logo             string  `json:"logo"`
	Level            string  `json:"level"`
	SignName         string  `json:"signName"`
	Year             int     `json:"year"`
	Major            string  `json:"major"`
	Class            string  `json:"class"`
	Realname         string  `json:"realname"`
	College          string  `json:"college"`
	Remark           string  `json:"remark"`
	Credit           float64 `json:"credit"`
	ShowSignInOut    IntBool `json:"showSignInOut"`
	OldID            int64   `json:"oldId"`
	AddStar          float64 `json:"addStar"`
	AddStarRemark    string  `json:"addStarRemark"`
	MultiSignOkCount int     `json:"multiSignOkCount"`
	IsMultiOk        IntBool `json:"isMultiOk"`
}

// ActivityMemberList 表示活动成员列表。
type ActivityMemberList struct {
	PageInfo PageInfo         `json:"pageInfo"`
	List     []ActivityMember `json:"list"`
}

// ListActivityMembers 获取活动成员列表。
func (c *Client) ListActivityMembers(ctx context.Context, activityID int64, page, limit int) (*ActivityMemberList, error) {
	if page <= 0 {
		page = 1
	}
	if limit <= 0 {
		limit = 10
	}
	env, err := c.do(ctx, http.MethodPost, "/apis/activity/member", nil, map[string]any{
		"activityId": activityID,
		"page":       page,
		"limit":      limit,
	}, requestOptions{})
	if err != nil {
		return nil, err
	}
	var result ActivityMemberList
	if err := decodeData(env, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// ActivityEvaluate 表示活动评价。
type ActivityEvaluate struct {
	ID          int64    `json:"id"`
	Realname    string   `json:"realname"`
	CollegeName string   `json:"collegeName"`
	Star        float64  `json:"star"`
	Content     string   `json:"content"`
	CreatedAt   string   `json:"createdAt"`
	Pics        []string `json:"pics"`
}

// ActivityEvaluateList 表示活动评价列表。
type ActivityEvaluateList struct {
	PageInfo PageInfo           `json:"pageInfo"`
	List     []ActivityEvaluate `json:"list"`
}

// ListActivityEvaluates 获取活动评价列表。
func (c *Client) ListActivityEvaluates(ctx context.Context, activityID int64, page, limit int) (*ActivityEvaluateList, error) {
	if page <= 0 {
		page = 1
	}
	if limit <= 0 {
		limit = 10
	}
	env, err := c.do(ctx, http.MethodPost, "/apis/activity/evaluate/list", nil, map[string]any{
		"activityId": activityID,
		"page":       page,
		"limit":      limit,
	}, requestOptions{})
	if err != nil {
		return nil, err
	}
	var result ActivityEvaluateList
	if err := decodeData(env, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// ActivityEvaluateRequest 是提交活动评价的参数。
type ActivityEvaluateRequest struct {
	ActivityID int64   `json:"activityId"`
	Star       float64 `json:"star"`
	Content    string  `json:"content"`
	Pics       []any   `json:"pics,omitempty"`
}

// SubmitActivityEvaluate 提交活动评价。
func (c *Client) SubmitActivityEvaluate(ctx context.Context, req ActivityEvaluateRequest) (*OperationResult, error) {
	if req.ActivityID == 0 {
		return nil, fmt.Errorf("%w: 活动 ID 不能为空", ErrInvalidArgument)
	}
	env, err := c.do(ctx, http.MethodPost, "/apis/activity/evaluate/add", nil, req, requestOptions{})
	if err != nil {
		return nil, err
	}
	return operationResult(env), nil
}

// ParsePlatformTime 按指定时区解析平台时间字符串（格式 2006-01-02 15:04:05）。loc 为空时默认使用 UTC+8。
func ParsePlatformTime(value string, loc *time.Location) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, fmt.Errorf("%w: 时间为空", ErrInvalidArgument)
	}
	if loc == nil {
		loc = CSTLocation()
	}
	t, err := time.ParseInLocation("2006-01-02 15:04:05", value, loc)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: 无法解析时间 %q: %w", ErrInvalidArgument, value, err)
	}
	return t, nil
}

// ParseActivityTime 按客户端配置的平台时区解析活动时间字符串。
func (c *Client) ParseActivityTime(value string) (time.Time, error) {
	return ParsePlatformTime(value, c.location)
}
