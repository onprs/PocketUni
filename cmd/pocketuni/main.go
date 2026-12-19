package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	pocketuni "github.com/onprs/PocketUni"
	"github.com/onprs/PocketUni/grab"
	"github.com/onprs/PocketUni/internal/envcfg"
	"github.com/onprs/PocketUni/internal/sessionfile"
)

var (
	buildVersion = pocketuni.Version
	buildCommit  = "none"
	buildDate    = "unknown"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) || errors.Is(err, context.Canceled) {
			return
		}
		fmt.Fprintln(os.Stderr, "错误:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		printUsage(stdout)
		return nil
	}
	cmd := args[0]
	rest := args[1:]
	switch cmd {
	case "login":
		return runLogin(rest, stdout, stderr)
	case "logout":
		return runLogout(rest, stdout, stderr)
	case "schools":
		return runSchools(rest, stdout, stderr)
	case "activities":
		return runActivities(rest, stdout, stderr)
	case "activity":
		return runActivity(rest, stdout, stderr)
	case "join":
		return runJoin(rest, stdout, stderr)
	case "cancel":
		return runCancel(rest, stdout, stderr)
	case "cancel-apply":
		return runCancelApply(rest, stdout, stderr)
	case "my":
		return runMyActivities(rest, stdout, stderr)
	case "credit":
		return runCredit(rest, stdout, stderr)
	case "grab":
		return runGrab(rest, stdout, stderr)
	case "version", "-v", "--version":
		return runVersion(rest, stdout, stderr)
	case "help", "-h", "--help":
		printUsage(stdout)
		return nil
	default:
		return fmt.Errorf("未知命令 %q，运行 pocketuni help 查看用法", cmd)
	}
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `PocketUni 第二课堂命令行工具

用法:
  pocketuni <命令> [参数]

命令:
  login         登录并缓存会话
  logout        退出登录并清除缓存会话
  schools       查询学校
  activities    查询活动列表
  activity      查看活动详情
  join          报名活动
  cancel        取消报名
  cancel-apply  提交取消报名申请
  my            查看我的活动
  credit        查看第二课堂学分
  grab          实时监控并自动抢活动
  version       显示版本信息

通用参数:
  --env <路径>       凭据文件路径，默认当前目录 .env
  --base-url <地址>  API 根地址，默认 https://apis.pocketuni.net
  --device <标识>    登录设备标识，默认 pc
  --session <路径>   本地会话缓存文件路径（空表示使用系统缓存目录）
  --no-session       禁用本地会话缓存
  --json             以 JSON 输出

示例:
  pocketuni activities --status 1 --sort 0 --limit 10
  pocketuni activity 379717063213057
  pocketuni join --answers answers.json 379717063213057
  pocketuni grab --dry-run --once
  pocketuni grab --id 123456 --dry-run
`)
}

type commonFlags struct {
	envPath     string
	baseURL     string
	device      string
	sessionPath string
	noSession   bool
	jsonOut     bool
}

func addCommonFlags(fs *flag.FlagSet) *commonFlags {
	c := &commonFlags{}
	fs.StringVar(&c.envPath, "env", "", "凭据文件路径")
	fs.StringVar(&c.baseURL, "base-url", "", "API 根地址")
	fs.StringVar(&c.device, "device", "", "登录设备标识")
	fs.StringVar(&c.sessionPath, "session", "", "本地会话缓存文件路径")
	fs.BoolVar(&c.noSession, "no-session", false, "禁用本地会话缓存")
	fs.BoolVar(&c.jsonOut, "json", false, "以 JSON 输出")
	return c
}

func parseFlags(fs *flag.FlagSet, args []string, stderr io.Writer) error {
	fs.SetOutput(stderr)
	return fs.Parse(args)
}

func resolveSessionStore(common *commonFlags) pocketuni.SessionStore {
	if common == nil || common.noSession {
		return nil
	}
	path := strings.TrimSpace(common.sessionPath)
	if path == "" {
		path = strings.TrimSpace(os.Getenv("POCKETUNI_SESSION"))
	}
	if path == "" {
		defaultPath, err := sessionfile.DefaultPath()
		if err != nil {
			return nil
		}
		path = defaultPath
	}
	return sessionfile.NewForBaseURL(path, common.baseURL)
}

func newClient(common *commonFlags) (*pocketuni.Client, error) {
	cfg := pocketuni.Config{}
	if common != nil {
		cfg.BaseURL = common.baseURL
		cfg.Device = common.device
		cfg.SessionStore = resolveSessionStore(common)
	}
	return pocketuni.NewClientE(cfg)
}

func loginFresh(ctx context.Context, common *commonFlags) (*pocketuni.Client, *envcfg.Credentials, *pocketuni.LoginResult, error) {
	creds, err := envcfg.Load(common.envPath)
	if err != nil {
		return nil, nil, nil, err
	}
	if creds.Username == "" || creds.Password == "" {
		return nil, &creds, nil, errors.New("缺少账号或密码，请检查 .env 中的 username 和 password")
	}
	device := strings.TrimSpace(common.device)
	if device == "" {
		device = creds.Device
	}
	cfgCommon := *common
	cfgCommon.device = device
	client, err := newClient(&cfgCommon)
	if err != nil {
		return nil, &creds, nil, err
	}

	if creds.SchoolID == 0 {
		if creds.School == "" {
			return nil, &creds, nil, errors.New("缺少学校，请检查 .env 中的 school 或 schoolId")
		}
		school, err := client.ResolveSchool(ctx, creds.School)
		if err != nil {
			return nil, &creds, nil, err
		}
		creds.School = school.Name
		creds.SchoolID = school.ID
	}
	result, err := client.Login(ctx, pocketuni.LoginRequest{
		UserName: creds.Username,
		Password: creds.Password,
		SID:      creds.SchoolID,
		Device:   device,
	})
	if err != nil {
		return nil, &creds, nil, err
	}
	if creds.School == "" {
		if info, err := client.GetSchoolInfo(ctx); err == nil {
			creds.School = info.Name
		}
	}
	return client, &creds, result, nil
}

func ensureAuthClient(ctx context.Context, common *commonFlags) (*pocketuni.Client, bool, error) {
	client, err := newClient(common)
	if err != nil {
		return nil, false, err
	}
	if loaded, err := client.RestoreSession(ctx); err == nil && loaded {
		session := client.Session()
		if !session.Expired(client.Now()) {
			return client, true, nil
		}
	}
	fresh, _, _, err := loginFresh(ctx, common)
	return fresh, false, err
}

// withAuthClient 使用缓存会话执行操作；若缓存会话已被服务端提前吊销（401），
// 自动清理旧缓存并在存在本地凭据时重新登录重试一次。
func withAuthClient(ctx context.Context, common *commonFlags, fn func(*pocketuni.Client) error) error {
	client, fromCache, err := ensureAuthClient(ctx, common)
	if err != nil {
		return err
	}
	err = fn(client)
	if err == nil || !fromCache || !pocketuni.IsUnauthorized(err) {
		return err
	}
	if store := resolveSessionStore(common); store != nil {
		_ = store.Clear(ctx)
	}
	fresh, _, _, loginErr := loginFresh(ctx, common)
	if loginErr != nil {
		return err
	}
	return fn(fresh)
}

func printJSON(w io.Writer, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	fmt.Fprintln(w, string(data))
	return nil
}

func runVersion(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	jsonOut := fs.Bool("json", false, "以 JSON 输出")
	if err := parseFlags(fs, args, stderr); err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(stdout, map[string]string{
			"version": buildVersion,
			"commit":  buildCommit,
			"date":    buildDate,
		})
	}
	fmt.Fprintf(stdout, "pocketuni %s (commit=%s, built=%s)\n", buildVersion, buildCommit, buildDate)
	return nil
}

func runLogin(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	common := addCommonFlags(fs)
	if err := parseFlags(fs, args, stderr); err != nil {
		return err
	}
	ctx := context.Background()
	client, creds, result, err := loginFresh(ctx, common)
	if err != nil {
		return err
	}
	expiresAt := time.Unix(result.Deadline, 0).In(client.Location())
	if common.jsonOut {
		payload := map[string]any{
			"school":    creds.School,
			"schoolId":  creds.SchoolID,
			"user":      result.BaseUserInfo,
			"expiresAt": expiresAt.Format(time.RFC3339),
		}
		return printJSON(stdout, payload)
	}
	user := result.BaseUserInfo
	displayName := user.Realname
	if displayName == "" {
		displayName = user.Nickname
	}
	if displayName == "" {
		displayName = user.Username
	}
	fmt.Fprintln(stdout, "登录成功")
	fmt.Fprintf(stdout, "学校: %s (%d)\n", creds.School, creds.SchoolID)
	fmt.Fprintf(stdout, "用户: %s (%s)\n", displayName, user.Username)
	if user.CollegeName != "" || user.ClassName != "" {
		fmt.Fprintf(stdout, "院系/班级: %s %s\n", user.CollegeName, user.ClassName)
	}
	if result.Deadline != 0 {
		fmt.Fprintf(stdout, "有效期至: %s\n", expiresAt.Format("2006-01-02 15:04:05 MST"))
	}
	return nil
}

func runLogout(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("logout", flag.ContinueOnError)
	common := addCommonFlags(fs)
	if err := parseFlags(fs, args, stderr); err != nil {
		return err
	}
	ctx := context.Background()
	client, err := newClient(common)
	if err != nil {
		return err
	}
	loaded, err := client.RestoreSession(ctx)
	if err != nil {
		return err
	}
	if loaded {
		if err := client.Logout(ctx); err != nil && !pocketuni.IsUnauthorized(err) {
			return err
		}
		if store := resolveSessionStore(common); store != nil {
			_ = store.Clear(ctx)
		}
	}
	if common.jsonOut {
		return printJSON(stdout, map[string]any{"loggedOut": true})
	}
	fmt.Fprintln(stdout, "已退出登录")
	return nil
}

func runSchools(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("schools", flag.ContinueOnError)
	common := addCommonFlags(fs)
	query := fs.String("query", "", "按名称或简称筛选")
	limit := fs.Int("limit", 50, "最多显示数量，0 表示不限制")
	if err := parseFlags(fs, args, stderr); err != nil {
		return err
	}
	ctx := context.Background()
	client, err := newClient(common)
	if err != nil {
		return err
	}
	var schools []pocketuni.School
	if strings.TrimSpace(*query) != "" {
		schools, err = client.FindSchools(ctx, *query)
	} else {
		schools, err = client.ListSchools(ctx)
	}
	if err != nil {
		return err
	}
	if common.jsonOut {
		return printJSON(stdout, schools)
	}
	total := len(schools)
	if *limit > 0 && len(schools) > *limit {
		schools = schools[:*limit]
	}
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "学校ID\t学校\t简称")
	for _, school := range schools {
		fmt.Fprintf(w, "%d\t%s\t%s\n", school.ID, school.Name, school.Short)
	}
	w.Flush()
	if len(schools) < total {
		fmt.Fprintf(stdout, "共 %d 所，已显示前 %d 所，可使用 --query 或 --limit 调整\n", total, len(schools))
	}
	return nil
}

func runActivities(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("activities", flag.ContinueOnError)
	common := addCommonFlags(fs)
	title := fs.String("title", "", "按活动名称搜索")
	status := fs.Int("status", 0, "活动状态：1 未开始，2 进行中，3 已结束")
	sortOrder := fs.Int("sort", 0, "排序：0 综合，1 即将开始，2 最热")
	page := fs.Int("page", 1, "页码")
	limit := fs.Int("limit", 10, "每页数量")
	puType := fs.Int("pu-type", -1, "活动类型，-1 表示默认")
	category := fs.String("category", "", "活动分类 ID，多个用逗号分隔")
	subCategory := fs.String("sub-category", "", "活动子分类 ID，多个用逗号分隔")
	years := fs.String("years", "", "参与年级 ID，多个用逗号分隔")
	cids := fs.String("cids", "", "归属院系 ID，多个用逗号分隔")
	oids := fs.String("oids", "", "归属组织 ID，多个用逗号分隔")
	if err := parseFlags(fs, args, stderr); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("多余参数: %s", strings.Join(fs.Args(), " "))
	}
	catIDs, err := parseInt64List(*category)
	if err != nil {
		return fmt.Errorf("--category 参数无效: %w", err)
	}
	subIDs, err := parseInt64List(*subCategory)
	if err != nil {
		return fmt.Errorf("--sub-category 参数无效: %w", err)
	}
	yearIDs, err := parseInt64List(*years)
	if err != nil {
		return fmt.Errorf("--years 参数无效: %w", err)
	}
	cidIDs, err := parseInt64List(*cids)
	if err != nil {
		return fmt.Errorf("--cids 参数无效: %w", err)
	}
	oidIDs, err := parseInt64List(*oids)
	if err != nil {
		return fmt.Errorf("--oids 参数无效: %w", err)
	}
	query := pocketuni.ActivityListQuery{
		Page:          *page,
		Limit:         *limit,
		Sort:          *sortOrder,
		Title:         *title,
		Status:        *status,
		Categorys:     catIDs,
		SubCategoryID: subIDs,
		AllowYears:    yearIDs,
		Cids:          cidIDs,
		Oids:          oidIDs,
	}
	if *puType >= 0 {
		value := *puType
		query.PUType = &value
	}

	ctx := context.Background()
	var result *pocketuni.ActivityListResult
	if err := withAuthClient(ctx, common, func(client *pocketuni.Client) error {
		var callErr error
		result, callErr = client.ListActivities(ctx, query)
		return callErr
	}); err != nil {
		return err
	}
	if common.jsonOut {
		return printJSON(stdout, result)
	}
	printActivityList(stdout, result)
	return nil
}

func printActivityList(stdout io.Writer, result *pocketuni.ActivityListResult) {
	if result == nil || len(result.List) == 0 {
		fmt.Fprintln(stdout, "暂无活动")
		return
	}
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\t状态\t报名开始\t开始时间\t已报名/上限\t名称")
	for _, item := range result.List {
		limitText := "不限"
		if item.AllowUserCount > 0 {
			limitText = strconv.Itoa(item.AllowUserCount)
		}
		fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%d/%s\t%s\n",
			item.ID, item.StatusName, item.JoinStartTime, item.StartTime,
			item.JoinUserCount, limitText, item.Name)
	}
	w.Flush()
	fmt.Fprintf(stdout, "第 %d 页，每页 %d 条，共 %d 条记录\n", result.PageInfo.Page, result.PageInfo.Limit, result.PageInfo.Count)
}

func runActivity(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("activity", flag.ContinueOnError)
	common := addCommonFlags(fs)
	withBasic := fs.Bool("basic", false, "同时获取活动基础信息")
	if err := parseFlags(fs, args, stderr); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("用法: pocketuni activity <活动ID>")
	}
	id, err := strconv.ParseInt(fs.Arg(0), 10, 64)
	if err != nil {
		return fmt.Errorf("活动 ID 无效: %w", err)
	}
	ctx := context.Background()
	var (
		detail *pocketuni.ActivityDetail
		fields []pocketuni.JoinMaterialField
		basic  *pocketuni.ActivityBasicInfo
	)
	if err := withAuthClient(ctx, common, func(client *pocketuni.Client) error {
		var callErr error
		detail, callErr = client.GetActivity(ctx, id)
		if callErr != nil {
			return callErr
		}
		fields, callErr = client.GetJoinMaterials(ctx, id)
		if callErr != nil {
			return callErr
		}
		if *withBasic {
			basic, callErr = client.GetActivityBasic(ctx, id)
			if callErr != nil {
				return callErr
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if common.jsonOut {
		payload := map[string]any{
			"detail":    detail,
			"materials": fields,
		}
		if basic != nil {
			payload["basic"] = basic
		}
		return printJSON(stdout, payload)
	}
	base := detail.BaseInfo
	fmt.Fprintf(stdout, "活动: %s\n", base.Name)
	fmt.Fprintf(stdout, "ID: %d\n", id)
	fmt.Fprintf(stdout, "状态: %s\n", base.StatusName)
	fmt.Fprintf(stdout, "学分: %g  银豆: %g\n", base.Credit, base.PUAmount)
	if base.CategoryName != "" {
		subCategory := ""
		if base.SubCategoryID != 0 {
			subCategory = fmt.Sprintf(" #%d", base.SubCategoryID)
		}
		fmt.Fprintf(stdout, "分类: %s%s\n", base.CategoryName, subCategory)
	}
	fmt.Fprintf(stdout, "报名时间: %s ~ %s\n", base.JoinStartTime, base.JoinEndTime)
	fmt.Fprintf(stdout, "活动时间: %s ~ %s\n", base.StartTime, base.EndTime)
	if base.Address != "" {
		fmt.Fprintf(stdout, "地点: %s\n", base.Address)
	}
	limitText := "不限"
	if base.AllowUserCount > 0 {
		limitText = strconv.Itoa(base.AllowUserCount)
	}
	fmt.Fprintf(stdout, "报名人数: %d/%s  签到: %d  签退: %d\n", base.JoinUserCount, limitText, base.SignInUserCount, base.SignOutUserCount)
	joined := "未报名"
	if detail.UserStatus.HasJoin.Bool() {
		joined = "已报名"
	}
	fmt.Fprintf(stdout, "我的状态: %s\n", joined)
	if len(detail.ButtonInfo) > 0 {
		parts := make([]string, 0, len(detail.ButtonInfo))
		for _, button := range detail.ButtonInfo {
			label := button.Name
			if button.Event != "" {
				label += "(" + button.Event + ")"
			}
			parts = append(parts, label)
		}
		fmt.Fprintf(stdout, "页面按钮: %s\n", strings.Join(parts, "，"))
	}
	if len(fields) == 0 {
		fmt.Fprintln(stdout, "报名材料: 无")
	} else {
		fmt.Fprintf(stdout, "报名材料: %d 项\n", len(fields))
		w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "字段ID\t类型\t必填\t名称")
		for _, field := range fields {
			typeName := map[int]string{1: "单行文本", 2: "多行文本", 3: "附件"}[field.Type]
			if typeName == "" {
				typeName = fmt.Sprintf("类型%d", field.Type)
			}
			required := "否"
			if field.Must != 0 {
				required = "是"
			}
			fmt.Fprintf(w, "%d\t%s\t%s\t%s\n", field.ID, typeName, required, field.Title)
		}
		w.Flush()
	}
	if basic != nil && (basic.College != nil || basic.Org != nil) {
		if basic.College != nil {
			fmt.Fprintf(stdout, "归属院系: %s\n", basic.College.Name)
		}
		if basic.Org != nil {
			fmt.Fprintf(stdout, "归属组织: %s\n", basic.Org.Name)
		}
	}
	return nil
}

func runJoin(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("join", flag.ContinueOnError)
	common := addCommonFlags(fs)
	answersPath := fs.String("answers", "", "报名材料答案 JSON 文件")
	if err := parseFlags(fs, args, stderr); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("用法: pocketuni join [--answers 文件] <活动ID>")
	}
	id, err := strconv.ParseInt(fs.Arg(0), 10, 64)
	if err != nil {
		return fmt.Errorf("活动 ID 无效: %w", err)
	}
	var answers []pocketuni.MaterialAnswer
	if *answersPath != "" {
		answers, err = loadAnswersFile(*answersPath)
		if err != nil {
			return err
		}
	}
	ctx := context.Background()
	var result *pocketuni.OperationResult
	err = withAuthClient(ctx, common, func(client *pocketuni.Client) error {
		var callErr error
		result, callErr = client.JoinActivity(ctx, id, answers...)
		return callErr
	})
	if err != nil {
		var required *pocketuni.MaterialsRequiredError
		if errors.As(err, &required) {
			fmt.Fprintln(stderr, "该活动需要填写报名材料：")
			printMaterialFields(stderr, required.Fields)
		}
		return err
	}
	if common.jsonOut {
		return printJSON(stdout, map[string]any{"activityId": id, "message": result.Message})
	}
	message := result.Message
	if message == "" {
		message = "报名成功"
	}
	fmt.Fprintln(stdout, message)
	return nil
}

func runCancel(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("cancel", flag.ContinueOnError)
	common := addCommonFlags(fs)
	if err := parseFlags(fs, args, stderr); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("用法: pocketuni cancel <活动ID>")
	}
	id, err := strconv.ParseInt(fs.Arg(0), 10, 64)
	if err != nil {
		return fmt.Errorf("活动 ID 无效: %w", err)
	}
	ctx := context.Background()
	var result *pocketuni.OperationResult
	if err := withAuthClient(ctx, common, func(client *pocketuni.Client) error {
		var callErr error
		result, callErr = client.CancelJoin(ctx, id)
		return callErr
	}); err != nil {
		return err
	}
	if common.jsonOut {
		return printJSON(stdout, map[string]any{"activityId": id, "message": result.Message})
	}
	message := result.Message
	if message == "" {
		message = "取消报名成功"
	}
	fmt.Fprintln(stdout, message)
	return nil
}

func runCancelApply(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("cancel-apply", flag.ContinueOnError)
	common := addCommonFlags(fs)
	reason := fs.String("reason", "", "取消报名原因")
	if err := parseFlags(fs, args, stderr); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("用法: pocketuni cancel-apply --reason <原因> <活动ID>")
	}
	if strings.TrimSpace(*reason) == "" {
		return errors.New("请通过 --reason 填写取消报名原因")
	}
	id, err := strconv.ParseInt(fs.Arg(0), 10, 64)
	if err != nil {
		return fmt.Errorf("活动 ID 无效: %w", err)
	}
	ctx := context.Background()
	var result *pocketuni.OperationResult
	if err := withAuthClient(ctx, common, func(client *pocketuni.Client) error {
		var callErr error
		result, callErr = client.CancelJoinApplication(ctx, id, *reason)
		return callErr
	}); err != nil {
		return err
	}
	if common.jsonOut {
		return printJSON(stdout, map[string]any{"activityId": id, "message": result.Message})
	}
	message := result.Message
	if message == "" {
		message = "取消报名申请已提交"
	}
	fmt.Fprintln(stdout, message)
	return nil
}

func runMyActivities(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("my", flag.ContinueOnError)
	common := addCommonFlags(fs)
	page := fs.Int("page", 1, "页码")
	limit := fs.Int("limit", 10, "每页数量")
	if err := parseFlags(fs, args, stderr); err != nil {
		return err
	}
	ctx := context.Background()
	var result *pocketuni.MyActivityListResult
	if err := withAuthClient(ctx, common, func(client *pocketuni.Client) error {
		var callErr error
		result, callErr = client.ListMyActivities(ctx, *page, *limit)
		return callErr
	}); err != nil {
		return err
	}
	if common.jsonOut {
		return printJSON(stdout, result)
	}
	if len(result.List) == 0 {
		fmt.Fprintln(stdout, "暂无已报名活动")
		return nil
	}
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\t状态码\t开始时间\t结束时间\t学分\t名称")
	for _, item := range result.List {
		fmt.Fprintf(w, "%d\t%d\t%s\t%s\t%g\t%s\n", item.ID, item.Status, item.StartTime, item.EndTime, item.Credit, item.Name)
	}
	w.Flush()
	fmt.Fprintf(stdout, "第 %d 页，共 %d 条记录\n", result.PageInfo.Page, result.PageInfo.Count)
	return nil
}

func runCredit(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("credit", flag.ContinueOnError)
	common := addCommonFlags(fs)
	year := fs.Int("year", 0, "学年筛选，0 表示当前")
	puType := fs.Int("pu-type", 0, "学分类型")
	details := fs.Bool("details", false, "同时显示活动类学分明细")
	page := fs.Int("page", 1, "明细分页页码")
	limit := fs.Int("limit", 10, "明细分页数量")
	if err := parseFlags(fs, args, stderr); err != nil {
		return err
	}
	ctx := context.Background()
	var (
		overview *pocketuni.CreditOverview
		modules  *pocketuni.CreditModules
		history  *pocketuni.CreditActivityHistory
	)
	if err := withAuthClient(ctx, common, func(client *pocketuni.Client) error {
		var callErr error
		overview, callErr = client.GetCreditOverview(ctx, pocketuni.CreditFilter{Year: *year, PUType: *puType})
		if callErr != nil {
			return callErr
		}
		modules, callErr = client.GetCreditActivityModules(ctx, *puType, *year)
		if callErr != nil {
			return callErr
		}
		if *details {
			history, callErr = client.ListCreditActivities(ctx, pocketuni.CreditHistoryQuery{
				Page:   *page,
				Limit:  *limit,
				Year:   *year,
				PUType: *puType,
			})
			if callErr != nil {
				return callErr
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if common.jsonOut {
		payload := map[string]any{
			"overview": overview,
			"modules":  modules,
		}
		if history != nil {
			payload["history"] = history
		}
		return printJSON(stdout, payload)
	}
	fmt.Fprintf(stdout, "总学分: %g  活动类: %g  成果类: %g\n", overview.TotalCredit, overview.ActivityCredit, overview.ApplyCredit)
	if modules != nil {
		fmt.Fprintln(stdout, "活动类模块:")
		for _, module := range modules.List {
			fmt.Fprintf(stdout, "  - %s: %g\n", module.Name, module.Credit)
		}
	}
	if history != nil {
		fmt.Fprintln(stdout, "活动类学分明细:")
		if len(history.List) == 0 {
			fmt.Fprintln(stdout, "  暂无记录")
		} else {
			w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "活动ID\t活动名称\t活动时间\t学分\t状态")
			for _, record := range history.List {
				fmt.Fprintf(w, "%d\t%s\t%s\t%g\t%s\n", record.ID, record.Name, record.StartTime, record.Credit, record.FinishStatus)
			}
			w.Flush()
			fmt.Fprintf(stdout, "第 %d 页，共 %d 条记录\n", history.PageInfo.Page, history.PageInfo.Count)
		}
	}
	return nil
}

type int64ListFlag []int64

func (f *int64ListFlag) String() string {
	parts := make([]string, len(*f))
	for i, v := range *f {
		parts[i] = strconv.FormatInt(v, 10)
	}
	return strings.Join(parts, ",")
}

func (f *int64ListFlag) Set(value string) error {
	v, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil {
		return err
	}
	*f = append(*f, v)
	return nil
}

type stringListFlag []string

func (f *stringListFlag) String() string { return strings.Join(*f, ",") }

func (f *stringListFlag) Set(value string) error {
	*f = append(*f, value)
	return nil
}

func runGrab(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("grab", flag.ContinueOnError)
	common := addCommonFlags(fs)
	var ids int64ListFlag
	var titles stringListFlag
	var excludes stringListFlag
	fs.Var(&ids, "id", "指定活动 ID，可重复使用")
	fs.Var(&titles, "title", "活动名称需包含的文字，可重复使用")
	fs.Var(&excludes, "exclude", "活动名称不能包含的文字，可重复使用")
	category := fs.String("category", "", "活动分类 ID，多个用逗号分隔")
	puType := fs.Int("pu-type", -1, "活动类型，-1 表示默认")
	status := fs.Int("status", 0, "活动状态筛选")
	pollInterval := fs.Duration("poll", time.Second, "列表轮询间隔")
	retryInterval := fs.Duration("retry-interval", 100*time.Millisecond, "报名重试间隔")
	retryWindow := fs.Duration("retry-window", 5*time.Second, "报名重试窗口")
	maxAttempts := fs.Int("max-attempts", 0, "最大报名尝试次数，0 表示在窗口内不限次数")
	preStart := fs.Duration("pre-start", 0, "报名开始前提前尝试的时间")
	joinTimeout := fs.Duration("join-timeout", 10*time.Second, "单次报名请求超时")
	syncTime := fs.Bool("sync-time", true, "启动前自动校准服务端时间偏差")
	dryRun := fs.Bool("dry-run", false, "演练模式，不实际提交报名")
	once := fs.Bool("once", false, "只扫描一轮")
	answersPath := fs.String("answers", "", "报名材料答案 JSON 文件")
	if err := parseFlags(fs, args, stderr); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("多余参数: %s", strings.Join(fs.Args(), " "))
	}
	catIDs, err := parseInt64List(*category)
	if err != nil {
		return fmt.Errorf("--category 参数无效: %w", err)
	}
	var answers []pocketuni.MaterialAnswer
	if *answersPath != "" {
		answers, err = loadAnswersFile(*answersPath)
		if err != nil {
			return err
		}
	}
	query := pocketuni.ActivityListQuery{
		Page:      1,
		Limit:     50,
		Sort:      0,
		Status:    *status,
		Categorys: catIDs,
	}
	if *puType >= 0 {
		value := *puType
		query.PUType = &value
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	client, fromCache, err := ensureAuthClient(ctx, common)
	if err != nil {
		return err
	}
	// 使用缓存会话启动长时抢活动前，优先校验会话有效性；若已被服务端吊销则清理缓存并回退重登。
	if fromCache {
		if _, authErr := client.ServerTime(ctx); pocketuni.IsUnauthorized(authErr) {
			if store := resolveSessionStore(common); store != nil {
				_ = store.Clear(ctx)
			}
			if fresh, _, _, loginErr := loginFresh(ctx, common); loginErr == nil {
				client = fresh
			} else {
				return authErr
			}
		}
	}
	if *syncTime {
		if offset, err := client.CalibrateTime(ctx); err == nil && !common.jsonOut {
			fmt.Fprintf(stdout, "已校准服务端时钟偏差: %s\n", offset.Round(time.Millisecond))
		}
	}

	cfg := grab.Config{
		IDs:                  ids,
		Query:                query,
		TitleContains:        titles,
		ExcludeTitleContains: excludes,
		PollInterval:         *pollInterval,
		RetryInterval:        *retryInterval,
		RetryWindow:          *retryWindow,
		MaxAttempts:          *maxAttempts,
		PreStart:             *preStart,
		JoinTimeout:          *joinTimeout,
		DryRun:               *dryRun,
		Once:                 *once,
		MaterialAnswers:      answers,
	}
	cfg.OnEvent = func(ev grab.Event) {
		if common.jsonOut {
			line, marshalErr := json.Marshal(ev)
			if marshalErr == nil {
				fmt.Fprintln(stdout, string(line))
			}
			return
		}
		printGrabEvent(stdout, stderr, ev)
	}
	summary, runErr := grab.Run(ctx, client, cfg)
	if runErr != nil && !errors.Is(runErr, context.Canceled) {
		return runErr
	}
	if summary != nil {
		if common.jsonOut {
			line, _ := json.Marshal(map[string]any{"summary": summary})
			fmt.Fprintln(stdout, string(line))
		} else {
			fmt.Fprintf(stdout, "扫描结果：发现 %d，安排 %d，报名成功 %d，跳过 %d，材料不足 %d，失败 %d，演练 %d，已结束忽略 %d，尝试 %d 次\n",
				summary.Discovered, summary.Scheduled, summary.Joined, summary.Skipped,
				summary.MaterialRequired, summary.Failed, summary.DryRun, summary.IgnoredEnded, summary.Attempts)
		}
	}
	return nil
}

func printGrabEvent(stdout, stderr io.Writer, ev grab.Event) {
	ts := ev.Time.Format("15:04:05.000")
	name := ev.Name
	if name != "" {
		name = " " + name
	}
	switch ev.Type {
	case grab.EventScheduled:
		atText := ""
		if ev.At != nil {
			atText = " 触发时间=" + ev.At.Format("2006-01-02 15:04:05")
		}
		fmt.Fprintf(stdout, "[%s] 已安排 id=%d%s%s %s\n", ts, ev.ActivityID, name, atText, ev.Message)
	case grab.EventJoined:
		fmt.Fprintf(stdout, "[%s] 报名成功 id=%d%s 第%d次尝试 %s\n", ts, ev.ActivityID, name, ev.Attempt, ev.Message)
	case grab.EventSkipped:
		fmt.Fprintf(stdout, "[%s] 跳过 id=%d%s 原因=%s\n", ts, ev.ActivityID, name, ev.Message)
	case grab.EventFailed:
		fmt.Fprintf(stdout, "[%s] 失败 id=%d%s %s %s\n", ts, ev.ActivityID, name, ev.Message, ev.Error)
	case grab.EventAttemptFailed:
		fmt.Fprintf(stdout, "[%s] 第%d次尝试失败 id=%d%s %s\n", ts, ev.Attempt, ev.ActivityID, name, ev.Error)
	case grab.EventMaterialRequired:
		fmt.Fprintf(stdout, "[%s] 需要报名材料 id=%d%s %s %s\n", ts, ev.ActivityID, name, ev.Message, ev.Error)
		printMaterialFields(stderr, ev.Fields)
	case grab.EventDryRun:
		fmt.Fprintf(stdout, "[%s] 演练触发 id=%d%s %s\n", ts, ev.ActivityID, name, ev.Message)
	default:
		fmt.Fprintf(stdout, "[%s] %s id=%d%s %s %s\n", ts, ev.Type, ev.ActivityID, name, ev.Message, ev.Error)
	}
}

func printMaterialFields(w io.Writer, fields []pocketuni.JoinMaterialField) {
	if len(fields) == 0 {
		return
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "  字段ID\t类型\t必填\t名称")
	for _, field := range fields {
		typeName := map[int]string{1: "单行文本", 2: "多行文本", 3: "附件"}[field.Type]
		if typeName == "" {
			typeName = fmt.Sprintf("类型%d", field.Type)
		}
		required := "否"
		if field.Must != 0 {
			required = "是"
		}
		fmt.Fprintf(tw, "  %d\t%s\t%s\t%s\n", field.ID, typeName, required, field.Title)
	}
	tw.Flush()
}

func loadAnswersFile(path string) ([]pocketuni.MaterialAnswer, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取报名材料答案失败: %w", err)
	}
	var answers []pocketuni.MaterialAnswer
	if err := json.Unmarshal(data, &answers); err != nil {
		return nil, fmt.Errorf("解析报名材料答案失败: %w", err)
	}
	return answers, nil
}

func parseInt64List(value string) ([]int64, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	parts := strings.Split(value, ",")
	result := make([]int64, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		n, err := strconv.ParseInt(part, 10, 64)
		if err != nil {
			return nil, err
		}
		result = append(result, n)
	}
	return result, nil
}
