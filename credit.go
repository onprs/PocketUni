package pocketuni

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
)

// CreditFilter 是学分明细筛选参数。
type CreditFilter struct {
	Year   int `json:"year,omitempty"`
	PUType int `json:"puType,omitempty"`
}

func (f CreditFilter) values() url.Values {
	q := url.Values{}
	if f.Year != 0 {
		q.Set("year", strconv.Itoa(f.Year))
	}
	q.Set("puType", strconv.Itoa(f.PUType))
	return q
}

// CreditConvert 表示折算学分。
type CreditConvert struct {
	TotalCredit    float64 `json:"totalCredit"`
	ActivityCredit float64 `json:"activityCredit"`
	ApplyCredit    float64 `json:"applyCredit"`
}

// CreditRank 表示学分排名。
type CreditRank struct {
	Rank  int    `json:"rank"`
	Over  int    `json:"over"`
	Level string `json:"level"`
}

// CreditOverview 表示第二课堂学分总览。
type CreditOverview struct {
	TotalCredit    float64       `json:"totalCredit"`
	ActivityCredit float64       `json:"activityCredit"`
	ApplyCredit    float64       `json:"applyCredit"`
	ConvertCredit  CreditConvert `json:"convertCredit"`
	Pai            CreditRank    `json:"pai"`
	TotalColorYes  string        `json:"totalColorYes"`
	TotalColorNot  string        `json:"totalColorNot"`
	Color          string        `json:"color"`
	ColorYes       string        `json:"colorYes"`
	ColorNot       string        `json:"colorNot"`
	BasicCredit    float64       `json:"basicCredit"`
	AppendCredit   float64       `json:"appendCredit"`
	ActivityTime   float64       `json:"activityTime"`
	ActivityCount  int           `json:"activityCount"`
	HabitScore     float64       `json:"habitScore"`
}

// GetCreditOverview 获取第二课堂学分总览。
func (c *Client) GetCreditOverview(ctx context.Context, filters ...CreditFilter) (*CreditOverview, error) {
	var query url.Values
	if len(filters) > 0 {
		query = filters[0].values()
	}
	env, err := c.do(ctx, http.MethodGet, "/apis/credit/index", query, nil, requestOptions{})
	if err != nil {
		return nil, err
	}
	var overview CreditOverview
	if err := decodeData(env, &overview); err != nil {
		return nil, err
	}
	return &overview, nil
}

// CreditModule 表示学分模块。
type CreditModule struct {
	Name     string         `json:"name"`
	Credit   float64        `json:"credit"`
	IsOther  int            `json:"isOther"`
	IDs      []int64        `json:"ids"`
	Children []CreditModule `json:"children"`
}

// CreditModules 表示学分模块列表。
type CreditModules struct {
	Credit        float64        `json:"credit"`
	ConvertCredit float64        `json:"convertCredit"`
	List          []CreditModule `json:"list"`
}

// GetCreditActivityModules 获取活动类学分模块。
func (c *Client) GetCreditActivityModules(ctx context.Context, puType, year int) (*CreditModules, error) {
	env, err := c.do(ctx, http.MethodGet, "/apis/credit/activity", CreditFilter{Year: year, PUType: puType}.values(), nil, requestOptions{})
	if err != nil {
		return nil, err
	}
	var modules CreditModules
	if err := decodeData(env, &modules); err != nil {
		return nil, err
	}
	return &modules, nil
}

// GetCreditApplyModules 获取成果类学分模块。
func (c *Client) GetCreditApplyModules(ctx context.Context, puType, year int) (*CreditModules, error) {
	env, err := c.do(ctx, http.MethodGet, "/apis/credit/apply", CreditFilter{Year: year, PUType: puType}.values(), nil, requestOptions{})
	if err != nil {
		return nil, err
	}
	var modules CreditModules
	if err := decodeData(env, &modules); err != nil {
		return nil, err
	}
	return &modules, nil
}

// CreditHistoryQuery 是学分记录查询参数。
type CreditHistoryQuery struct {
	Page   int     `json:"page,omitempty"`
	Limit  int     `json:"limit,omitempty"`
	Year   int     `json:"year,omitempty"`
	Name   string  `json:"name,omitempty"`
	Type   int     `json:"type,omitempty"`
	IDs    []int64 `json:"ids,omitempty"`
	PUType int     `json:"puType,omitempty"`
}

func (q CreditHistoryQuery) payload() map[string]any {
	page := q.Page
	if page <= 0 {
		page = 1
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 10
	}
	historyType := q.Type
	if historyType == 0 {
		historyType = 1
	}
	return map[string]any{
		"page":   page,
		"limit":  limit,
		"year":   q.Year,
		"name":   q.Name,
		"type":   historyType,
		"ids":    q.IDs,
		"puType": q.PUType,
	}
}

// CreditActivityRecord 表示活动类学分记录。
type CreditActivityRecord struct {
	IsScored         string          `json:"isScored"`
	ID               int64           `json:"id"`
	Name             string          `json:"name"`
	StartTime        string          `json:"startTime"`
	EndTime          string          `json:"endTime"`
	IsSignIn         string          `json:"isSignIn"`
	IsSignOut        string          `json:"isSignOut"`
	FinishAt         string          `json:"finishAt"`
	Credit           float64         `json:"credit"`
	LimitStr         string          `json:"limitStr"`
	SignType         int             `json:"signType"`
	FinishStatus     string          `json:"finishStatus"`
	PUAmount         float64         `json:"puAmount"`
	IsDel            IntBool         `json:"isdel"`
	FinishReason     string          `json:"finishReason"`
	NoCreditReason   string          `json:"noCreditReason"`
	MultiSign        json.RawMessage `json:"multiSign"`
	MultiSignOkCount json.RawMessage `json:"multiSignOkCount"`
}

// CreditActivityHistory 表示活动类学分记录列表。
type CreditActivityHistory struct {
	PageInfo PageInfo               `json:"pageInfo"`
	List     []CreditActivityRecord `json:"list"`
}

// ListCreditActivities 获取活动类学分明细。
func (c *Client) ListCreditActivities(ctx context.Context, query CreditHistoryQuery) (*CreditActivityHistory, error) {
	env, err := c.do(ctx, http.MethodPost, "/apis/credit/activityList", nil, query.payload(), requestOptions{})
	if err != nil {
		return nil, err
	}
	var result CreditActivityHistory
	if err := decodeData(env, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// CreditApplyHistory 表示成果类学分记录列表。
type CreditApplyHistory struct {
	PageInfo PageInfo         `json:"pageInfo"`
	List     []map[string]any `json:"list"`
}

// ListCreditApplies 获取成果类学分明细。
func (c *Client) ListCreditApplies(ctx context.Context, query CreditHistoryQuery) (*CreditApplyHistory, error) {
	env, err := c.do(ctx, http.MethodPost, "/apis/credit/applyList", nil, query.payload(), requestOptions{})
	if err != nil {
		return nil, err
	}
	var result CreditApplyHistory
	if err := decodeData(env, &result); err != nil {
		return nil, err
	}
	return &result, nil
}
