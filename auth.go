package pocketuni

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// School 表示学校信息。
type School struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Short  string `json:"short"`
	CasURL string `json:"casUrl,omitempty"`
}

// ListSchools 获取平台学校列表。
func (c *Client) ListSchools(ctx context.Context) ([]School, error) {
	env, err := c.do(ctx, http.MethodGet, "/uc/school/list", nil, nil, requestOptions{noAuth: true, noRelogin: true})
	if err != nil {
		return nil, err
	}
	var data struct {
		List []School `json:"list"`
	}
	if err := decodeData(env, &data); err != nil {
		return nil, err
	}
	return data.List, nil
}

// FindSchools 按名称或简称模糊查找学校。
func (c *Client) FindSchools(ctx context.Context, keyword string) ([]School, error) {
	schools, err := c.ListSchools(ctx)
	if err != nil {
		return nil, err
	}
	keyword = strings.TrimSpace(strings.ToLower(keyword))
	if keyword == "" {
		return schools, nil
	}
	var result []School
	for _, s := range schools {
		if strings.Contains(strings.ToLower(s.Name), keyword) || strings.Contains(strings.ToLower(s.Short), keyword) {
			result = append(result, s)
		}
	}
	return result, nil
}

// ResolveSchool 按学校全称查找学校 ID。
func (c *Client) ResolveSchool(ctx context.Context, name string) (School, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return School{}, fmt.Errorf("%w: 学校名称不能为空", ErrInvalidArgument)
	}
	schools, err := c.ListSchools(ctx)
	if err != nil {
		return School{}, err
	}
	for _, s := range schools {
		if strings.EqualFold(strings.TrimSpace(s.Name), name) {
			return s, nil
		}
	}
	needle := strings.ToLower(name)
	var suggestions []string
	for _, s := range schools {
		if strings.Contains(strings.ToLower(s.Name), needle) {
			suggestions = append(suggestions, fmt.Sprintf("%s(%s)", s.Name, s.Short))
			if len(suggestions) == 5 {
				break
			}
		}
	}
	if len(suggestions) > 0 {
		return School{}, fmt.Errorf("%w: 未找到学校 %q，你可能想找：%s", ErrInvalidArgument, name, strings.Join(suggestions, "、"))
	}
	return School{}, fmt.Errorf("%w: 未找到学校 %q", ErrInvalidArgument, name)
}

// LoginRequest 是账号登录参数。
type LoginRequest struct {
	UserName string `json:"userName"`
	Password string `json:"password"`
	SID      int64  `json:"sid"`
	Device   string `json:"device,omitempty"`
	Type     int    `json:"type,omitempty"`
	Phone    string `json:"phone,omitempty"`
	Code     string `json:"code,omitempty"`
	Ticket   string `json:"ticket,omitempty"`
}

// MobileLogin 表示登录后的手机号确认状态。
type MobileLogin struct {
	NeedCheck bool   `json:"needCheck"`
	SID       int64  `json:"sid"`
	Username  string `json:"username"`
	Phone     string `json:"phone"`
}

// UserInfo 表示当前登录用户信息。
type UserInfo struct {
	ID               int64      `json:"id"`
	SID              int64      `json:"sid"`
	RoleID           int64      `json:"roleID"`
	RoleAliasID      int64      `json:"roleAliasID"`
	RoleAliasName    string     `json:"roleAliasName"`
	RoleType         int        `json:"roleType"`
	Degree           int        `json:"degree"`
	DegreeName       string     `json:"degreeName"`
	Bid              int64      `json:"bid"`
	Cid              int64      `json:"cid"`
	Oid              int64      `json:"oid"`
	Username         string     `json:"username"`
	Realname         string     `json:"realname"`
	Nickname         string     `json:"nickname"`
	Gender           int        `json:"gender"`
	CardType         int        `json:"cardtype"`
	CardNo           string     `json:"cardno"`
	Yid              int64      `json:"yid"`
	Mid              int64      `json:"mid"`
	ClassID          int64      `json:"classID"`
	NYear            int        `json:"nYear"`
	Mobile           string     `json:"mobile"`
	PoliticalID      int64      `json:"politicalID"`
	Job              string     `json:"job"`
	Hobby            string     `json:"hobby"`
	Category         int        `json:"category"`
	CreatedAt        string     `json:"createdAt"`
	UpdatedAt        string     `json:"updatedAt"`
	ClassName        string     `json:"className"`
	Major            string     `json:"major"`
	CollegeName      string     `json:"collegeName"`
	Year             string     `json:"year"`
	CreditName       string     `json:"creditName"`
	PoliticalName    string     `json:"politicalName"`
	HasChangedGender int        `json:"hasChangedGender"`
	IsTourist        int        `json:"isTourist"`
	FirstRegister    int        `json:"firstRegister"`
	Avatar           UserAvatar `json:"avatar"`
	ClassInfos       JSONAny    `json:"classInfos"`
}

// UserAvatar 表示头像信息。
type UserAvatar struct {
	ID   int64  `json:"id"`
	URL  string `json:"url"`
	Name string `json:"name"`
}

// JSONAny 兼容任意 JSON 字段。
type JSONAny = any

// LoginResult 表示登录结果。
type LoginResult struct {
	Token        string      `json:"token"`
	SID          int64       `json:"sid"`
	Deadline     int64       `json:"deadline"`
	BaseUserInfo UserInfo    `json:"baseUserInfo"`
	MobileLogin  MobileLogin `json:"mobileLogin"`
	OldUserInfo  JSONAny     `json:"oldUserInfo"`
	YouthAuth    JSONAny     `json:"youthAuth"`
}

func (c *Client) loginInternal(ctx context.Context, req LoginRequest) (*LoginResult, string, error) {
	if strings.TrimSpace(req.UserName) == "" {
		return nil, "", fmt.Errorf("%w: 账号不能为空", ErrInvalidArgument)
	}
	if req.Password == "" {
		return nil, "", fmt.Errorf("%w: 密码不能为空", ErrInvalidArgument)
	}
	if req.SID == 0 {
		return nil, "", fmt.Errorf("%w: 学校 ID 不能为空", ErrInvalidArgument)
	}
	device := strings.TrimSpace(req.Device)
	if device == "" {
		device = c.defaultDevice
	}
	if device == "" {
		device = DefaultDevice
	}
	req.Device = device

	env, err := c.do(ctx, http.MethodPost, "/uc/user/login", nil, req, requestOptions{noAuth: true, noRelogin: true})
	if err != nil {
		return nil, "", err
	}
	var result LoginResult
	if err := decodeData(env, &result); err != nil {
		return nil, "", err
	}
	if result.Token == "" {
		return nil, "", errors.New("pocketuni: 登录响应中缺少 token")
	}
	if result.SID == 0 {
		result.SID = req.SID
	}
	if result.MobileLogin.NeedCheck {
		return nil, "", &MobileVerificationRequiredError{Result: &result}
	}
	return &result, device, nil
}

// Login 使用账号密码登录，并在客户端内保存会话；若配置了 SessionStore 会先持久化再提交内存状态。
func (c *Client) Login(ctx context.Context, req LoginRequest) (*LoginResult, error) {
	c.reloginMu.Lock()
	defer c.reloginMu.Unlock()

	result, device, err := c.loginInternal(ctx, req)
	if err != nil {
		return nil, err
	}

	sid := result.SID
	if sid == 0 {
		sid = req.SID
	}
	snapshot := Session{
		Token:    result.Token,
		SID:      sid,
		Deadline: result.Deadline,
		Device:   device,
	}

	if err := c.persistSession(ctx, snapshot); err != nil {
		return nil, err
	}

	c.mu.Lock()
	c.sessionEpoch++
	c.token = snapshot.Token
	c.sid = snapshot.SID
	c.deadline = snapshot.Deadline
	c.device = snapshot.Device
	c.username = req.UserName
	c.password = req.Password
	c.loginSID = snapshot.SID
	c.loginDevice = device
	c.loginType = req.Type
	c.mu.Unlock()

	c.notifySessionChange(snapshot)
	return result, nil
}

func (c *Client) relogin(ctx context.Context, oldToken string) error {
	c.reloginMu.Lock()
	defer c.reloginMu.Unlock()

	c.mu.RLock()
	startEpoch := c.sessionEpoch
	currentToken := c.token
	username := c.username
	password := c.password
	loginSID := c.loginSID
	loginDevice := c.loginDevice
	loginType := c.loginType
	c.mu.RUnlock()

	if currentToken != "" && currentToken != oldToken {
		return nil
	}
	if username == "" || password == "" || loginSID == 0 {
		return ErrUnauthorized
	}

	result, device, err := c.loginInternal(ctx, LoginRequest{
		UserName: username,
		Password: password,
		SID:      loginSID,
		Device:   loginDevice,
		Type:     loginType,
	})
	if err != nil {
		return err
	}

	sid := result.SID
	if sid == 0 {
		sid = loginSID
	}
	snapshot := Session{
		Token:    result.Token,
		SID:      sid,
		Deadline: result.Deadline,
		Device:   device,
	}

	// 检查在途重登期间是否已被 ClearSession/Logout/SetSessionState 变更会话代际。
	c.mu.RLock()
	epochUnchanged := c.sessionEpoch == startEpoch && c.username != ""
	c.mu.RUnlock()
	if !epochUnchanged {
		return ErrUnauthorized
	}

	if err := c.persistSession(ctx, snapshot); err != nil {
		return err
	}

	c.mu.Lock()
	if c.sessionEpoch != startEpoch || c.username == "" {
		c.mu.Unlock()
		if c.sessionStore != nil {
			_ = c.sessionStore.Clear(ctx)
		}
		return ErrUnauthorized
	}
	c.sessionEpoch++
	c.token = snapshot.Token
	c.sid = snapshot.SID
	c.deadline = snapshot.Deadline
	c.device = snapshot.Device
	c.mu.Unlock()

	c.notifySessionChange(snapshot)
	return nil
}

// CurrentUser 获取当前登录用户信息。
func (c *Client) CurrentUser(ctx context.Context) (*UserInfo, error) {
	env, err := c.do(ctx, http.MethodGet, "/uc/user/infocurr", nil, nil, requestOptions{})
	if err != nil {
		return nil, err
	}
	var user UserInfo
	if err := decodeData(env, &user); err != nil {
		return nil, err
	}
	return &user, nil
}

// Logout 退出当前会话并清理持久化存储。
func (c *Client) Logout(ctx context.Context) error {
	_, err := c.do(ctx, http.MethodGet, "/uc/user/exit", nil, nil, requestOptions{noRelogin: true})
	if err != nil {
		return err
	}
	c.ClearSession()
	if c.sessionStore != nil {
		if clearErr := c.sessionStore.Clear(ctx); clearErr != nil {
			return clearErr
		}
	}
	return nil
}

// OrgInfo 表示学校下的院系或组织。
type OrgInfo struct {
	ID        int64  `json:"id"`
	SID       int64  `json:"sid"`
	Name      string `json:"name"`
	Sort      int    `json:"sort"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

// SchoolInfo 表示学校详细信息。
type SchoolInfo struct {
	ID          int64     `json:"id"`
	Area        int       `json:"area"`
	Province    string    `json:"province"`
	City        string    `json:"city"`
	Short       string    `json:"short"`
	Name        string    `json:"name"`
	LogoPic     string    `json:"logoPic"`
	LogoID      int64     `json:"logoId"`
	ShowPic     string    `json:"showPic"`
	ShowID      int64     `json:"showId"`
	CreditName  string    `json:"credit_name"`
	CollegeInfo []OrgInfo `json:"collegeInfo"`
	OrgInfo     []OrgInfo `json:"orgInfo"`
	Linkman     string    `json:"linkman"`
	CreatedAt   string    `json:"created_at"`
	UpdatedAt   string    `json:"updated_at"`
}

// GetSchoolInfo 获取当前学校信息。
func (c *Client) GetSchoolInfo(ctx context.Context) (*SchoolInfo, error) {
	env, err := c.do(ctx, http.MethodGet, "/uc/school/info", nil, nil, requestOptions{})
	if err != nil {
		return nil, err
	}
	var info SchoolInfo
	if err := decodeData(env, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

// SchoolModule 表示学校启用的功能模块。
type SchoolModule struct {
	Name   string `json:"name"`
	Short  string `json:"short"`
	Status int    `json:"status"`
}

// ListSchoolModules 获取学校启用的功能模块。
func (c *Client) ListSchoolModules(ctx context.Context) ([]SchoolModule, error) {
	env, err := c.do(ctx, http.MethodPost, "/apis/mapping/module", nil, map[string]any{}, requestOptions{})
	if err != nil {
		return nil, err
	}
	var data struct {
		List []SchoolModule `json:"list"`
	}
	if err := decodeData(env, &data); err != nil {
		return nil, err
	}
	return data.List, nil
}

// IsModuleEnabled 判断学校是否启用了指定模块。
func (c *Client) IsModuleEnabled(ctx context.Context, short string) (bool, error) {
	modules, err := c.ListSchoolModules(ctx)
	if err != nil {
		return false, err
	}
	for _, m := range modules {
		if m.Short == short {
			return m.Status == 1, nil
		}
	}
	return false, nil
}

// ServerTime 获取平台服务端当前时间。
func (c *Client) ServerTime(ctx context.Context) (time.Time, error) {
	env, err := c.do(ctx, http.MethodGet, "/apis/system/time", nil, nil, requestOptions{})
	if err != nil {
		return time.Time{}, err
	}
	var data struct {
		Timestamp int64 `json:"timestamp"`
	}
	if err := decodeData(env, &data); err != nil {
		return time.Time{}, err
	}
	if data.Timestamp == 0 {
		return time.Time{}, errors.New("pocketuni: 服务端时间响应无效")
	}
	return time.Unix(data.Timestamp, 0), nil
}

// EstimateClockOffset 根据请求起止时刻与服务端整秒时间戳估算时钟偏差。
func EstimateClockOffset(reqStart, reqEnd time.Time, serverTimestamp int64) time.Duration {
	mid := reqStart.Add(reqEnd.Sub(reqStart) / 2)
	// 服务端返回整秒，取该秒中点作为估计值。
	estimated := time.Unix(serverTimestamp, 0).Add(500 * time.Millisecond)
	return estimated.Sub(mid)
}

// SyncServerTime 估算本地时间与服务端时间的偏差（服务端精度为秒），不修改客户端当前偏移。
func (c *Client) SyncServerTime(ctx context.Context) (time.Duration, error) {
	start := c.nowFn()
	server, err := c.ServerTime(ctx)
	if err != nil {
		return 0, err
	}
	end := c.nowFn()
	return EstimateClockOffset(start, end, server.Unix()), nil
}

// CalibrateTime 获取服务端时间偏差并应用到当前客户端，后续签名与抢活动调度均使用校准后时钟。
func (c *Client) CalibrateTime(ctx context.Context) (time.Duration, error) {
	offset, err := c.SyncServerTime(ctx)
	if err != nil {
		return 0, err
	}
	c.SetClockOffset(offset)
	return offset, nil
}

// UserHomeStats 表示首页个人统计。
type UserHomeStats struct {
	ShowAddEvent IntBool `json:"showAddEvent"`
	Credit       float64 `json:"credit"`
	CX           string  `json:"cx"`
	Event        int     `json:"event"`
	Tribe        int     `json:"tribe"`
	PUAmount     float64 `json:"puAmount"`
	Star         float64 `json:"star"`
}

// GetUserHomeStats 获取首页个人统计。
func (c *Client) GetUserHomeStats(ctx context.Context) (*UserHomeStats, error) {
	env, err := c.do(ctx, http.MethodPost, "/apis/user/pc-info", nil, map[string]any{}, requestOptions{})
	if err != nil {
		return nil, err
	}
	var stats UserHomeStats
	if err := decodeData(env, &stats); err != nil {
		return nil, err
	}
	return &stats, nil
}

// IntBool 兼容 0/1、true/false 与 null 的布尔值。
type IntBool int

// UnmarshalJSON 实现 JSON 反序列化。
func (b *IntBool) UnmarshalJSON(data []byte) error {
	text := strings.TrimSpace(string(data))
	switch text {
	case "", "null", "false", "0":
		*b = 0
		return nil
	case "true", "1":
		*b = 1
		return nil
	}
	var n int
	if err := json.Unmarshal(data, &n); err != nil {
		var f float64
		if err2 := json.Unmarshal(data, &f); err2 != nil {
			return fmt.Errorf("pocketuni: 无法解析布尔字段 %s", text)
		}
		*b = IntBool(f)
		return nil
	}
	*b = IntBool(n)
	return nil
}

// Bool 返回布尔值。
func (b IntBool) Bool() bool { return b != 0 }

// Int 返回整数值。
func (b IntBool) Int() int { return int(b) }

// String 便于输出。
func (b IntBool) String() string { return strconv.Itoa(int(b)) }
