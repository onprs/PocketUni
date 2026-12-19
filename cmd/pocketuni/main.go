package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	pocketuni "github.com/onprs/PocketUni"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) || errors.Is(err, context.Canceled) {
			return
		}
		fmt.Fprintln(os.Stderr, "错误:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		printUsage()
		return nil
	}
	cmd := args[0]
	rest := args[1:]
	switch cmd {
	case "login":
		return runLogin(rest)
	case "schools":
		return runSchools(rest)
	case "activities":
		return runActivities(rest)
	case "activity":
		return runActivity(rest)
	case "join":
		return runJoin(rest)
	case "cancel":
		return runCancel(rest)
	case "cancel-apply":
		return runCancelApply(rest)
	case "my":
		return runMyActivities(rest)
	case "credit":
		return runCredit(rest)
	case "grab":
		return runGrab(rest)
	case "help", "-h", "--help":
		printUsage()
		return nil
	default:
		return fmt.Errorf("未知命令 %q，运行 pocketuni help 查看用法", cmd)
	}
}

func printUsage() {
	fmt.Print(`PocketUni 第二课堂命令行工具

用法:
  pocketuni <命令> [参数]

命令:
  login         登录并验证账号
  schools       查询学校
  activities    查询活动列表
  activity      查看活动详情
  join          报名活动
  cancel        取消报名
  cancel-apply  提交取消报名申请
  my            查看我的活动
  credit        查看第二课堂学分
  grab          实时监控并自动抢活动

通用参数:
  --env <路径>       凭据文件路径，默认当前目录 .env
  --base-url <地址>  API 根地址，默认 https://apis.pocketuni.net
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
	envPath string
	baseURL string
	jsonOut bool
}

func addCommonFlags(fs *flag.FlagSet) *commonFlags {
	c := &commonFlags{}
	fs.StringVar(&c.envPath, "env", "", "凭据文件路径")
	fs.StringVar(&c.baseURL, "base-url", "", "API 根地址")
	fs.BoolVar(&c.jsonOut, "json", false, "以 JSON 输出")
	return c
}

func parseFlags(fs *flag.FlagSet, args []string) error {
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	return nil
}

func newClient(baseURL string) *pocketuni.Client {
	return pocketuni.NewClient(pocketuni.Config{BaseURL: baseURL})
}

func loginFromEnv(ctx context.Context, common *commonFlags) (*pocketuni.Client, *pocketuni.Credentials, *pocketuni.LoginResult, error) {
	creds, err := pocketuni.LoadCredentials(common.envPath)
	if err != nil {
		return nil, nil, nil, err
	}
	if creds.Username == "" || creds.Password == "" {
		return nil, &creds, nil, errors.New("缺少账号或密码，请检查 .env 中的 username 和 password")
	}
	client := newClient(common.baseURL)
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

func printJSON(v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(data))
	return nil
}

func runLogin(args []string) error {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	common := addCommonFlags(fs)
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	ctx := context.Background()
	client, creds, result, err := loginFromEnv(ctx, common)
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
		return printJSON(payload)
	}
	user := result.BaseUserInfo
	displayName := user.Realname
	if displayName == "" {
		displayName = user.Nickname
	}
	if displayName == "" {
		displayName = user.Username
	}
	fmt.Println("登录成功")
	fmt.Printf("学校: %s (%d)\n", creds.School, creds.SchoolID)
	fmt.Printf("用户: %s (%s)\n", displayName, user.Username)
	if user.CollegeName != "" || user.ClassName != "" {
		fmt.Printf("院系/班级: %s %s\n", user.CollegeName, user.ClassName)
	}
	if result.Deadline != 0 {
		fmt.Printf("有效期至: %s\n", expiresAt.Format("2006-01-02 15:04:05 MST"))
	}
	return nil
}

func runSchools(args []string) error {
	fs := flag.NewFlagSet("schools", flag.ContinueOnError)
	common := addCommonFlags(fs)
	query := fs.String("query", "", "按名称或简称筛选")
	limit := fs.Int("limit", 50, "最多显示数量，0 表示不限制")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	ctx := context.Background()
	client := newClient(common.baseURL)
	var schools []pocketuni.School
	var err error
	if strings.TrimSpace(*query) != "" {
		schools, err = client.FindSchools(ctx, *query)
	} else {
		schools, err = client.ListSchools(ctx)
	}
	if err != nil {
		return err
	}
	if common.jsonOut {
		return printJSON(schools)
	}
	total := len(schools)
	if *limit > 0 && len(schools) > *limit {
		schools = schools[:*limit]
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "学校ID\t学校\t简称")
	for _, school := range schools {
		fmt.Fprintf(w, "%d\t%s\t%s\n", school.ID, school.Name, school.Short)
	}
	w.Flush()
	if len(schools) < total {
		fmt.Printf("共 %d 所，已显示前 %d 所，可使用 --query 或 --limit 调整\n", total, len(schools))
	}
	return nil
}

func runActivities(args []string) error {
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
	if err := parseFlags(fs, args); err != nil {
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
	client, _, _, err := loginFromEnv(ctx, common)
	if err != nil {
		return err
	}
	result, err := client.ListActivities(ctx, query)
	if err != nil {
		return err
	}
	if common.jsonOut {
		return printJSON(result)
	}
	printActivityList(result)
	return nil
}

func printActivityList(result *pocketuni.ActivityListResult) {
	if result == nil || len(result.List) == 0 {
		fmt.Println("暂无活动")
		return
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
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
	fmt.Printf("第 %d 页，每页 %d 条，共 %d 条记录\n", result.PageInfo.Page, result.PageInfo.Limit, result.PageInfo.Count)
}

func runActivity(args []string) error {
	fs := flag.NewFlagSet("activity", flag.ContinueOnError)
	common := addCommonFlags(fs)
	withBasic := fs.Bool("basic", false, "同时获取活动基础信息")
	if err := parseFlags(fs, args); err != nil {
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
	client, _, _, err := loginFromEnv(ctx, common)
	if err != nil {
		return err
	}
	detail, err := client.GetActivity(ctx, id)
	if err != nil {
		return err
	}
	fields, err := client.GetJoinMaterials(ctx, id)
	if err != nil {
		return err
	}
	var basic *pocketuni.ActivityBasicInfo
	if *withBasic {
		basic, err = client.GetActivityBasic(ctx, id)
		if err != nil {
			return err
		}
	}
	if common.jsonOut {
		payload := map[string]any{
			"detail":    detail,
			"materials": fields,
		}
		if basic != nil {
			payload["basic"] = basic
		}
		return printJSON(payload)
	}
	base := detail.BaseInfo
	fmt.Printf("活动: %s\n", base.Name)
	fmt.Printf("ID: %d\n", id)
	fmt.Printf("状态: %s\n", base.StatusName)
	fmt.Printf("学分: %g  银豆: %g\n", base.Credit, base.PUAmount)
	if base.CategoryName != "" {
		subCategory := ""
		if base.SubCategoryID != 0 {
			subCategory = fmt.Sprintf(" #%d", base.SubCategoryID)
		}
		fmt.Printf("分类: %s%s\n", base.CategoryName, subCategory)
	}
	fmt.Printf("报名时间: %s ~ %s\n", base.JoinStartTime, base.JoinEndTime)
	fmt.Printf("活动时间: %s ~ %s\n", base.StartTime, base.EndTime)
	if base.Address != "" {
		fmt.Printf("地点: %s\n", base.Address)
	}
	limitText := "不限"
	if base.AllowUserCount > 0 {
		limitText = strconv.Itoa(base.AllowUserCount)
	}
	fmt.Printf("报名人数: %d/%s  签到: %d  签退: %d\n", base.JoinUserCount, limitText, base.SignInUserCount, base.SignOutUserCount)
	joined := "未报名"
	if detail.UserStatus.HasJoin.Bool() {
		joined = "已报名"
	}
	fmt.Printf("我的状态: %s\n", joined)
	if len(detail.ButtonInfo) > 0 {
		parts := make([]string, 0, len(detail.ButtonInfo))
		for _, button := range detail.ButtonInfo {
			label := button.Name
			if button.Event != "" {
				label += "(" + button.Event + ")"
			}
			parts = append(parts, label)
		}
		fmt.Printf("页面按钮: %s\n", strings.Join(parts, "，"))
	}
	if len(fields) == 0 {
		fmt.Println("报名材料: 无")
	} else {
		fmt.Printf("报名材料: %d 项\n", len(fields))
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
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
			fmt.Printf("归属院系: %s\n", basic.College.Name)
		}
		if basic.Org != nil {
			fmt.Printf("归属组织: %s\n", basic.Org.Name)
		}
	}
	return nil
}

func runJoin(args []string) error {
	fs := flag.NewFlagSet("join", flag.ContinueOnError)
	common := addCommonFlags(fs)
	answersPath := fs.String("answers", "", "报名材料答案 JSON 文件")
	if err := parseFlags(fs, args); err != nil {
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
	client, _, _, err := loginFromEnv(ctx, common)
	if err != nil {
		return err
	}
	result, err := client.JoinActivity(ctx, id, answers...)
	if err != nil {
		var required *pocketuni.MaterialsRequiredError
		if errors.As(err, &required) {
			fmt.Fprintln(os.Stderr, "该活动需要填写报名材料：")
			printMaterialFields(required.Fields)
		}
		return err
	}
	if common.jsonOut {
		return printJSON(map[string]any{"activityId": id, "message": result.Message})
	}
	message := result.Message
	if message == "" {
		message = "报名成功"
	}
	fmt.Println(message)
	return nil
}

func runCancel(args []string) error {
	fs := flag.NewFlagSet("cancel", flag.ContinueOnError)
	common := addCommonFlags(fs)
	if err := parseFlags(fs, args); err != nil {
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
	client, _, _, err := loginFromEnv(ctx, common)
	if err != nil {
		return err
	}
	result, err := client.CancelJoin(ctx, id)
	if err != nil {
		return err
	}
	if common.jsonOut {
		return printJSON(map[string]any{"activityId": id, "message": result.Message})
	}
	message := result.Message
	if message == "" {
		message = "取消报名成功"
	}
	fmt.Println(message)
	return nil
}

func runCancelApply(args []string) error {
	fs := flag.NewFlagSet("cancel-apply", flag.ContinueOnError)
	common := addCommonFlags(fs)
	reason := fs.String("reason", "", "取消报名原因")
	if err := parseFlags(fs, args); err != nil {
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
	client, _, _, err := loginFromEnv(ctx, common)
	if err != nil {
		return err
	}
	result, err := client.CancelJoinApplication(ctx, id, *reason)
	if err != nil {
		return err
	}
	if common.jsonOut {
		return printJSON(map[string]any{"activityId": id, "message": result.Message})
	}
	message := result.Message
	if message == "" {
		message = "取消报名申请已提交"
	}
	fmt.Println(message)
	return nil
}

func runMyActivities(args []string) error {
	fs := flag.NewFlagSet("my", flag.ContinueOnError)
	common := addCommonFlags(fs)
	page := fs.Int("page", 1, "页码")
	limit := fs.Int("limit", 10, "每页数量")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	ctx := context.Background()
	client, _, _, err := loginFromEnv(ctx, common)
	if err != nil {
		return err
	}
	result, err := client.ListMyActivities(ctx, *page, *limit)
	if err != nil {
		return err
	}
	if common.jsonOut {
		return printJSON(result)
	}
	if len(result.List) == 0 {
		fmt.Println("暂无已报名活动")
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\t状态码\t报名时间\t活动时间\t学分\t名称")
	for _, item := range result.List {
		fmt.Fprintf(w, "%d\t%d\t%s\t%s\t%g\t%s\n", item.ID, item.Status, item.StartTime, item.EndTime, item.Credit, item.Name)
	}
	w.Flush()
	fmt.Printf("第 %d 页，共 %d 条记录\n", result.PageInfo.Page, result.PageInfo.Count)
	return nil
}

func runCredit(args []string) error {
	fs := flag.NewFlagSet("credit", flag.ContinueOnError)
	common := addCommonFlags(fs)
	year := fs.Int("year", 0, "学年筛选，0 表示当前")
	puType := fs.Int("pu-type", 0, "学分类型")
	details := fs.Bool("details", false, "同时显示活动类学分明细")
	page := fs.Int("page", 1, "明细分页页码")
	limit := fs.Int("limit", 10, "明细分页数量")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	ctx := context.Background()
	client, _, _, err := loginFromEnv(ctx, common)
	if err != nil {
		return err
	}
	overview, err := client.GetCreditOverview(ctx, pocketuni.CreditFilter{Year: *year, PUType: *puType})
	if err != nil {
		return err
	}
	modules, err := client.GetCreditActivityModules(ctx, *puType, *year)
	if err != nil {
		return err
	}
	var history *pocketuni.CreditActivityHistory
	if *details {
		history, err = client.ListCreditActivities(ctx, pocketuni.CreditHistoryQuery{
			Page:   *page,
			Limit:  *limit,
			Year:   *year,
			PUType: *puType,
		})
		if err != nil {
			return err
		}
	}
	if common.jsonOut {
		payload := map[string]any{
			"overview": overview,
			"modules":  modules,
		}
		if history != nil {
			payload["history"] = history
		}
		return printJSON(payload)
	}
	fmt.Printf("总学分: %g  活动类: %g  成果类: %g\n", overview.TotalCredit, overview.ActivityCredit, overview.ApplyCredit)
	if modules != nil {
		fmt.Println("活动类模块:")
		for _, module := range modules.List {
			fmt.Printf("  - %s: %g\n", module.Name, module.Credit)
		}
	}
	if history != nil {
		fmt.Println("活动类学分明细:")
		if len(history.List) == 0 {
			fmt.Println("  暂无记录")
		} else {
			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "活动ID\t活动名称\t活动时间\t学分\t状态")
			for _, record := range history.List {
				fmt.Fprintf(w, "%d\t%s\t%s\t%g\t%s\n", record.ID, record.Name, record.StartTime, record.Credit, record.FinishStatus)
			}
			w.Flush()
			fmt.Printf("第 %d 页，共 %d 条记录\n", history.PageInfo.Page, history.PageInfo.Count)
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

func runGrab(args []string) error {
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
	dryRun := fs.Bool("dry-run", false, "演练模式，不实际提交报名")
	once := fs.Bool("once", false, "只扫描一轮")
	answersPath := fs.String("answers", "", "报名材料答案 JSON 文件")
	if err := parseFlags(fs, args); err != nil {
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
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	client, _, _, err := loginFromEnv(ctx, common)
	if err != nil {
		return err
	}
	cfg := pocketuni.GrabConfig{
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
	cfg.OnEvent = func(ev pocketuni.GrabEvent) {
		if common.jsonOut {
			line, marshalErr := json.Marshal(ev)
			if marshalErr == nil {
				fmt.Println(string(line))
			}
			return
		}
		printGrabEvent(ev)
	}
	summary, runErr := client.AutoGrab(ctx, cfg)
	if runErr != nil && !errors.Is(runErr, context.Canceled) {
		return runErr
	}
	if summary != nil {
		if common.jsonOut {
			line, _ := json.Marshal(map[string]any{"summary": summary})
			fmt.Println(string(line))
		} else {
			fmt.Printf("扫描结果：发现 %d，安排 %d，报名成功 %d，跳过 %d，材料不足 %d，失败 %d，演练 %d，已结束忽略 %d，尝试 %d 次\n",
				summary.Discovered, summary.Scheduled, summary.Joined, summary.Skipped,
				summary.MaterialRequired, summary.Failed, summary.DryRun, summary.IgnoredEnded, summary.Attempts)
		}
	}
	return nil
}

func printGrabEvent(ev pocketuni.GrabEvent) {
	ts := ev.Time.Format("15:04:05.000")
	name := ev.Name
	if name != "" {
		name = " " + name
	}
	switch ev.Type {
	case pocketuni.GrabEventScheduled:
		atText := ""
		if ev.At != nil {
			atText = " 触发时间=" + ev.At.Format("2006-01-02 15:04:05")
		}
		fmt.Printf("[%s] 已安排 id=%d%s%s %s\n", ts, ev.ActivityID, name, atText, ev.Message)
	case pocketuni.GrabEventJoined:
		fmt.Printf("[%s] 报名成功 id=%d%s 第%d次尝试 %s\n", ts, ev.ActivityID, name, ev.Attempt, ev.Message)
	case pocketuni.GrabEventSkipped:
		fmt.Printf("[%s] 跳过 id=%d%s 原因=%s\n", ts, ev.ActivityID, name, ev.Message)
	case pocketuni.GrabEventFailed:
		fmt.Printf("[%s] 失败 id=%d%s %s %s\n", ts, ev.ActivityID, name, ev.Message, ev.Error)
	case pocketuni.GrabEventAttemptFailed:
		fmt.Printf("[%s] 第%d次尝试失败 id=%d%s %s\n", ts, ev.Attempt, ev.ActivityID, name, ev.Error)
	case pocketuni.GrabEventMaterialRequired:
		fmt.Printf("[%s] 需要报名材料 id=%d%s %s %s\n", ts, ev.ActivityID, name, ev.Message, ev.Error)
		printMaterialFields(ev.Fields)
	case pocketuni.GrabEventDryRun:
		fmt.Printf("[%s] 演练触发 id=%d%s %s\n", ts, ev.ActivityID, name, ev.Message)
	default:
		fmt.Printf("[%s] %s id=%d%s %s %s\n", ts, ev.Type, ev.ActivityID, name, ev.Message, ev.Error)
	}
}

func printMaterialFields(fields []pocketuni.JoinMaterialField) {
	if len(fields) == 0 {
		return
	}
	w := tabwriter.NewWriter(os.Stderr, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "  字段ID\t类型\t必填\t名称")
	for _, field := range fields {
		typeName := map[int]string{1: "单行文本", 2: "多行文本", 3: "附件"}[field.Type]
		if typeName == "" {
			typeName = fmt.Sprintf("类型%d", field.Type)
		}
		required := "否"
		if field.Must != 0 {
			required = "是"
		}
		fmt.Fprintf(w, "  %d\t%s\t%s\t%s\n", field.ID, typeName, required, field.Title)
	}
	w.Flush()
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
