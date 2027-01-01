package lottery

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	model "go-fiber-starter/internal/model/lottery"
	"go-fiber-starter/pkg/config"
	"go-fiber-starter/pkg/db"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type jisuResponse struct {
	Status json.Number     `json:"status"`
	Msg    string          `json:"msg"`
	Result json.RawMessage `json:"result"`
}

type SyncResult struct {
	Draw           *DrawHistoryItem `json:"draw,omitempty"`
	LotteryCode    string           `json:"lotteryCode"`
	Issue          string           `json:"issue,omitempty"`
	RequestedCount int              `json:"requestedCount"`
	SyncedCount    int              `json:"syncedCount"`
}

type SyncOptions struct {
	Issue string
	Start int
	Count int
}

type BatchSyncResult struct {
	Results []SyncResult `json:"results"`
}

type saveDrawOptions struct {
	ExpectedIssue    string
	ExpectedDrawDate time.Time
}

func SyncLatestDraw(ctx context.Context, code string, issue string) (*SyncResult, error) {
	if strings.TrimSpace(issue) != "" {
		return SyncDrawIssue(ctx, code, issue)
	}

	lotteryType, err := getLotteryType(code)
	if err != nil {
		return nil, err
	}
	definition, err := GetDefinition(code)
	if err != nil {
		return nil, err
	}
	if config.Current.Jisu.AppKey == "" {
		return nil, fmt.Errorf("未配置极速数据 appkey")
	}

	expectedIssue, expectedDrawDate, err := resolveLatestSyncTarget(definition, issue)
	if err != nil {
		return nil, err
	}

	item, err := fetchLatestDraw(ctx, lotteryType, issue)
	if err != nil {
		return nil, err
	}

	saved, savedIssue, err := saveDrawItem(lotteryType, item, saveDrawOptions{
		ExpectedIssue:    expectedIssue,
		ExpectedDrawDate: expectedDrawDate,
	})
	if err != nil {
		return nil, err
	}
	if err := settleByIssue(code, savedIssue); err != nil {
		return nil, err
	}

	result := &SyncResult{
		Draw:           syncedDrawItem(code, savedIssue),
		LotteryCode:    code,
		Issue:          savedIssue,
		RequestedCount: 1,
	}
	if saved {
		result.SyncedCount = 1
	}
	return result, nil
}

func SyncDrawIssue(ctx context.Context, code string, issue string) (*SyncResult, error) {
	return syncDrawIssueForDay(ctx, code, issue, time.Time{})
}

func syncDrawIssueForDay(ctx context.Context, code, issue string, requiredDay time.Time) (*SyncResult, error) {
	lotteryType, err := getLotteryType(code)
	if err != nil {
		return nil, err
	}
	definition, err := GetDefinition(code)
	if err != nil {
		return nil, err
	}
	if config.Current.Jisu.AppKey == "" {
		return nil, fmt.Errorf("未配置极速数据 appkey")
	}

	expectedIssue, expectedDrawDate, err := resolveLatestSyncTarget(definition, issue)
	if err != nil {
		return nil, err
	}
	if expectedIssue == "" {
		return nil, fmt.Errorf("请提供需要补全的开奖期号")
	}

	item, err := fetchLatestDraw(ctx, lotteryType, expectedIssue)
	if err != nil {
		if isNoDrawDataError(err) {
			return &SyncResult{
				LotteryCode:    code,
				Issue:          expectedIssue,
				RequestedCount: 1,
				SyncedCount:    0,
			}, nil
		}
		return nil, err
	}
	if itemIssue := normalizeIssueByCode(code, extractString(item, "issueno", "issue")); !containsString(issueAliases(code, expectedIssue), itemIssue) {
		return &SyncResult{
			LotteryCode:    code,
			Issue:          expectedIssue,
			RequestedCount: 1,
			SyncedCount:    0,
		}, nil
	}

	// 旧期号仅用于识别错位。缺少原始开奖日时，不能用日历推算的日期反过来证明期号正确。
	if !requiredDay.IsZero() {
		providerDay := parseDrawDate(extractString(item, "opendate", "awardtime", "drawdate"))
		if providerDay.IsZero() || !normalizeDateOnly(providerDay).Equal(normalizeDateOnly(requiredDay)) {
			return nil, fmt.Errorf("极速数据第 %s 期开奖日期与票据不符或缺失，未更改票据", expectedIssue)
		}
	}

	saved, savedIssue, err := saveDrawItem(lotteryType, item, saveDrawOptions{
		ExpectedIssue:    expectedIssue,
		ExpectedDrawDate: expectedDrawDate,
	})
	if err != nil {
		return nil, err
	}
	if err := settleByIssue(code, savedIssue); err != nil {
		return nil, err
	}

	result := &SyncResult{
		Draw:           syncedDrawItem(code, savedIssue),
		LotteryCode:    code,
		Issue:          savedIssue,
		RequestedCount: 1,
	}
	if saved {
		result.SyncedCount = 1
	}
	return result, nil
}

func isNoDrawDataError(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "暂无") ||
		strings.Contains(message, "无数据") ||
		strings.Contains(message, "没有数据") ||
		strings.Contains(message, "未找到") ||
		strings.Contains(message, "not found") ||
		strings.Contains(message, "no data")
}

func SyncDrawHistory(ctx context.Context, code string, options SyncOptions) (*SyncResult, error) {
	if strings.TrimSpace(options.Issue) != "" {
		return SyncDrawIssue(ctx, code, options.Issue)
	}

	lotteryType, err := getLotteryType(code)
	if err != nil {
		return nil, err
	}
	if config.Current.Jisu.AppKey == "" {
		return nil, fmt.Errorf("未配置极速数据 appkey")
	}

	count := options.Count
	if count <= 0 {
		count = 100
	}

	syncedCount := 0
	offset := max(0, options.Start)
	remaining := count
	issues := make(map[string]struct{})
	for remaining > 0 {
		pageSize := min(20, remaining)
		items, err := fetchDrawHistory(ctx, lotteryType, options.Issue, offset, pageSize)
		if err != nil {
			return nil, err
		}
		if len(items) == 0 {
			break
		}

		for _, item := range items {
			saved, issue, saveErr := saveDrawItem(lotteryType, item, saveDrawOptions{})
			if saveErr != nil {
				return nil, saveErr
			}
			if issue != "" {
				issues[issue] = struct{}{}
			}
			if saved {
				syncedCount++
			}
		}

		if len(items) < pageSize {
			break
		}

		offset += len(items)
		remaining -= len(items)
	}

	for issue := range issues {
		if err := settleByIssue(code, issue); err != nil {
			return nil, err
		}
	}

	return &SyncResult{
		LotteryCode:    code,
		RequestedCount: count,
		SyncedCount:    syncedCount,
	}, nil
}

func SyncMultipleDraws(ctx context.Context, codes []string, options SyncOptions) (*BatchSyncResult, error) {
	targetCodes := codes
	if len(targetCodes) == 0 {
		definitions := ListDefinitions()
		targetCodes = make([]string, 0, len(definitions))
		for _, definition := range definitions {
			if definition.Enabled {
				targetCodes = append(targetCodes, definition.Code)
			}
		}
	}

	results := make([]SyncResult, 0, len(targetCodes))
	for _, code := range targetCodes {
		result, err := SyncDrawHistory(ctx, code, options)
		if err != nil {
			return nil, err
		}
		results = append(results, *result)
	}

	return &BatchSyncResult{Results: results}, nil
}

func fetchLatestDraw(ctx context.Context, lotteryType model.LotteryType, issue string) (map[string]any, error) {
	requestURL := fmt.Sprintf(
		"%s/caipiao/query?appkey=%s&caipiaoid=%s&issueno=%s",
		strings.TrimRight(config.Current.Jisu.BaseURL, "/"),
		url.QueryEscape(config.Current.Jisu.AppKey),
		url.QueryEscape(lotteryType.RemoteLotteryID),
		url.QueryEscape(formatRemoteIssue(lotteryType.Code, issue)),
	)

	parsed, err := requestJisu(ctx, requestURL)
	if err != nil {
		return nil, err
	}
	return extractSingleItem(parsed.Result)
}

func formatRemoteIssue(code string, issue string) string {
	issue = strings.TrimSpace(issue)
	if code == "dlt" && len(issue) == 7 && strings.HasPrefix(issue, "20") && isDigits(issue) {
		return issue[2:]
	}
	return issue
}

func fetchDrawHistory(ctx context.Context, lotteryType model.LotteryType, issue string, start int, count int) ([]map[string]any, error) {
	query := url.Values{}
	query.Set("appkey", config.Current.Jisu.AppKey)
	query.Set("caipiaoid", lotteryType.RemoteLotteryID)
	if strings.TrimSpace(issue) != "" {
		query.Set("issueno", strings.TrimSpace(issue))
	} else {
		query.Set("start", strconv.Itoa(start))
		query.Set("num", strconv.Itoa(count))
	}
	requestURL := fmt.Sprintf("%s/caipiao/history?%s", strings.TrimRight(config.Current.Jisu.BaseURL, "/"), query.Encode())

	parsed, err := requestJisu(ctx, requestURL)
	if err != nil {
		return nil, err
	}
	return extractItems(parsed.Result)
}

func findHistoryItemByIssue(code string, issue string, items []map[string]any) (map[string]any, bool) {
	aliases := issueAliases(code, issue)
	for _, item := range items {
		itemIssue := normalizeIssueByCode(code, extractString(item, "issueno", "issue"))
		if itemIssue == "" || containsString(aliases, itemIssue) {
			return item, true
		}
	}
	return nil, false
}

func requestJisu(ctx context.Context, requestURL string) (*jisuResponse, error) {
	startedAt := time.Now()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		logThirdPartyFailure("jisuapi", http.MethodGet, requestURL, map[string]any{
			"url": maskURL(requestURL),
		}, nil, 0, startedAt, err)
		return nil, err
	}

	client := &http.Client{Timeout: time.Duration(max(10, config.Current.Jisu.TimeoutSeconds)) * time.Second}
	response, err := client.Do(request)
	if err != nil {
		logThirdPartyFailure("jisuapi", http.MethodGet, requestURL, map[string]any{
			"url": maskURL(requestURL),
		}, nil, 0, startedAt, err)
		return nil, err
	}
	defer response.Body.Close()

	body, err := io.ReadAll(response.Body)
	if err != nil {
		logThirdPartyFailure("jisuapi", http.MethodGet, requestURL, map[string]any{
			"url": maskURL(requestURL),
		}, nil, response.StatusCode, startedAt, err)
		return nil, err
	}
	if response.StatusCode >= http.StatusBadRequest {
		requestErr := fmt.Errorf("开奖同步失败: %s", string(body))
		logThirdPartyFailure("jisuapi", http.MethodGet, requestURL, map[string]any{
			"url": maskURL(requestURL),
		}, body, response.StatusCode, startedAt, requestErr)
		return nil, requestErr
	}

	// 极速数据的状态码既可能是数字，也可能是数字字符串。缺失、空值和小数都不能视作成功。
	parsed := jisuResponse{}
	decodeErr := json.Unmarshal(body, &parsed)
	status, statusErr := parsed.Status.Int64()
	var requestErr error
	switch {
	case decodeErr != nil || statusErr != nil:
		requestErr = fmt.Errorf("极速数据响应格式或状态码异常，无法确认开奖")
	case status != 0:
		requestErr = fmt.Errorf("开奖同步失败: %s（极速数据状态码 %d）", resolveValue(parsed.Msg, "未返回错误说明"), status)
	}
	if requestErr != nil {
		logThirdPartyFailure("jisuapi", http.MethodGet, requestURL, map[string]any{
			"url": maskURL(requestURL),
		}, body, response.StatusCode, startedAt, requestErr)
		return nil, requestErr
	}
	logThirdPartySuccess("jisuapi", http.MethodGet, requestURL, map[string]any{
		"url": maskURL(requestURL),
	}, body, response.StatusCode, startedAt)
	return &parsed, nil
}

func saveDrawItem(lotteryType model.LotteryType, item map[string]any, options saveDrawOptions) (bool, string, error) {
	definition, err := GetDefinition(lotteryType.Code)
	if err != nil {
		return false, "", err
	}

	// 休市会使按星期推算的期号偏移，不能用推算期号覆盖接口已公布的期号。
	issue := normalizeIssueByCode(lotteryType.Code, extractString(item, "issueno", "issue"))
	providerDate := parseDrawDate(extractString(item, "opendate", "awardtime", "drawdate"))
	if issue == "" {
		if !options.ExpectedDrawDate.IsZero() && !normalizeDateOnly(providerDate).Equal(normalizeDateOnly(options.ExpectedDrawDate)) {
			return false, "", nil
		}
		issue = options.ExpectedIssue
	} else if issue != options.ExpectedIssue {
		options.ExpectedDrawDate = time.Time{}
	}

	redNumbers, blueNumbers := parseDrawNumbers(lotteryType, item)
	if issue == "" || redNumbers == "" || blueNumbers == "" {
		return false, "", nil
	}

	// 大乐透新旧期号共用同一条记录，避免重新同步时插入第二条开奖。
	var existing []model.DrawResult
	if err := db.DB.Where("lottery_code = ? AND issue IN ?", lotteryType.Code, issueAliases(lotteryType.Code, issue)).
		Limit(2).Find(&existing).Error; err != nil {
		return false, "", err
	}
	if len(existing) > 1 {
		return false, "", fmt.Errorf("%s %s 有多条开奖记录，暂不覆盖", lotteryType.Code, issue)
	}
	isCreate := len(existing) == 0
	draw := model.DrawResult{LotteryCode: lotteryType.Code, Issue: issue}
	if !isCreate {
		draw = existing[0]
		draw.Issue = issue
	}
	previousDate := draw.DrawDate
	if !providerDate.IsZero() || draw.DrawDate.IsZero() {
		updateDrawDate(&draw, resolveDrawDateForSave(definition, issue, options.ExpectedDrawDate, providerDate))
	}
	sameResult := draw.RedNumbers == redNumbers && draw.BlueNumbers == blueNumbers && (providerDate.IsZero() || normalizeDateOnly(previousDate).Equal(normalizeDateOnly(providerDate)))
	draw.RedNumbers = redNumbers
	draw.BlueNumbers = blueNumbers
	draw.SaleAmount = parseFloat(item["saleamount"])
	draw.PrizePoolAmount = parseFloatValues(item["poolamount"], item["totalmoney"])
	draw.Source = "jisuapi"
	draw.RawPayload = mustJSON(item)

	err = db.DB.Transaction(func(tx *gorm.DB) error {
		// 同一事务内刷新主数据、奖级和历史核对结论，避免读到半次同步。
		draw.VerificationAttempt = nil
		if isCreate {
			if err := tx.Create(&draw).Error; err != nil {
				return err
			}
		}
		records := buildDrawPrizes(draw.Id, item)
		preservePrizes := !isCreate && sameResult && len(records) == 0
		if !isCreate {
			// 同期开奖只返回号码时，不能清空已同步的奖级。
			if preservePrizes {
				if err := tx.Where("draw_result_id = ?", draw.Id).Find(&records).Error; err != nil {
					return err
				}
			} else if err := tx.Where("draw_result_id = ?", draw.Id).Delete(&model.DrawPrize{}).Error; err != nil {
				return err
			}
			if draw.Official != nil && !draw.Official.RefreshFailed {
				draw.VerificationMessage = ""
				draw.PrizeDetails = records
				draw.VerificationStatus = compareAndComplete(draw, draw.Official)
			} else if draw.Official == nil {
				draw.VerificationStatus = ""
				draw.VerificationMessage = ""
			}
			if err := tx.Omit("PrizeDetails").Save(&draw).Error; err != nil {
				return err
			}
		}
		if preservePrizes || len(records) == 0 {
			return nil
		}
		return tx.Create(&records).Error
	})
	if err != nil {
		return false, "", err
	}
	return true, issue, nil
}

func parseDrawNumbers(lotteryType model.LotteryType, item map[string]any) (string, string) {
	mainNumbers := parseSpaceNumbers(extractString(item, "number", "awardnum"))
	referNumbers := parseSpaceNumbers(extractString(item, "refernumber", "blue"))

	if len(mainNumbers) >= lotteryType.RedCount && len(referNumbers) >= lotteryType.BlueCount {
		return formatNumbers(mainNumbers[:lotteryType.RedCount]), formatNumbers(referNumbers[:lotteryType.BlueCount])
	}

	combined := append(append([]int(nil), mainNumbers...), referNumbers...)
	if len(combined) < lotteryType.RedCount+lotteryType.BlueCount {
		return "", ""
	}

	redNumbers := combined[:lotteryType.RedCount]
	blueNumbers := combined[lotteryType.RedCount : lotteryType.RedCount+lotteryType.BlueCount]
	return formatNumbers(redNumbers), formatNumbers(blueNumbers)
}

func buildDrawPrizes(drawID uuid.UUID, item map[string]any) []model.DrawPrize {
	prizeItems := normalizePrizeItems(item["prize"])
	if len(prizeItems) == 0 {
		prizeItems = normalizePrizeItems(item)
	}
	if len(prizeItems) == 0 {
		return nil
	}

	records := make([]model.DrawPrize, 0, len(prizeItems))
	for _, prizeItem := range prizeItems {
		records = append(records, model.DrawPrize{
			DrawResultID: drawID,
			PrizeName:    normalizePrizeName(extractString(prizeItem, "name", "prizename")),
			PrizeRule:    extractString(prizeItem, "requirement", "require", "rule"),
			WinnerCount:  parseInt(prizeItem["num"]),
			SingleBonus:  parseFloat(prizeItem["singlebonus"]),
		})
	}

	return records
}

func normalizePrizeItems(raw any) []map[string]any {
	if raw == nil {
		return nil
	}

	switch actual := raw.(type) {
	case string:
		var items []map[string]any
		if json.Unmarshal([]byte(actual), &items) == nil {
			return items
		}
		return nil
	case []map[string]any:
		return actual
	case []any:
		result := make([]map[string]any, 0, len(actual))
		for _, item := range actual {
			if record, ok := item.(map[string]any); ok {
				result = append(result, record)
			}
		}
		return result
	case map[string]any:
		if _, hasName := actual["prizename"]; hasName {
			return []map[string]any{actual}
		}
		if _, hasName := actual["name"]; hasName && actual["singlebonus"] != nil {
			return []map[string]any{actual}
		}
	}

	return nil
}

func settleByIssue(code string, issue string) error {
	if issue == "" {
		return nil
	}
	definition, err := GetDefinition(code)
	if err != nil {
		return err
	}
	return settleSyncedIssue(definition, issue, false)
}

func cleanupUnfinalDrawByIssue(code string, issue string) error {
	if issue == "" {
		return nil
	}

	return db.DB.Transaction(func(tx *gorm.DB) error {
		draws := make([]model.DrawResult, 0)
		if err := tx.Where("lottery_code = ? AND issue IN ?", code, issueAliases(code, issue)).Find(&draws).Error; err != nil {
			return err
		}
		drawIDs := make([]uuid.UUID, 0, len(draws))
		for _, draw := range draws {
			if !isUnfinalDrawResult(draw) {
				continue
			}
			drawIDs = append(drawIDs, draw.Id)
		}
		if len(drawIDs) == 0 {
			return nil
		}
		if err := tx.Where("draw_result_id IN ?", drawIDs).Delete(&model.DrawPrize{}).Error; err != nil {
			return err
		}
		if err := tx.Where("id IN ?", drawIDs).Delete(&model.DrawResult{}).Error; err != nil {
			return err
		}
		if err := resetTicketsPendingByIssueWithDB(tx, code, issue); err != nil {
			return err
		}
		return resetRecommendationsPendingByIssueWithDB(tx, code, issue)
	})
}

func isUnfinalDrawResult(draw model.DrawResult) bool {
	return false
}

func normalizePrizeName(value string) string {
	switch value {
	case "1", "一等奖":
		return "一等奖"
	case "2", "二等奖":
		return "二等奖"
	case "3", "三等奖":
		return "三等奖"
	case "4", "四等奖":
		return "四等奖"
	case "5", "五等奖":
		return "五等奖"
	case "6", "六等奖":
		return "六等奖"
	default:
		return value
	}
}

func parseSpaceNumbers(value string) []int {
	tokens := numberPattern.FindAllString(value, -1)
	numbers := make([]int, 0, len(tokens))
	for _, token := range tokens {
		number, err := strconv.Atoi(token)
		if err == nil {
			numbers = append(numbers, number)
		}
	}
	return numbers
}

func parseDrawDate(value string) time.Time {
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"} {
		timestamp, err := time.ParseInLocation(layout, value, time.Local)
		if err == nil {
			return timestamp
		}
	}
	return time.Time{}
}

func resolveLatestSyncTarget(definition Definition, requestedIssue string) (string, time.Time, error) {
	canonicalIssue := normalizeIssueByCode(definition.Code, requestedIssue)
	if canonicalIssue != "" {
		drawDate, ok, err := resolveLocalDrawByIssue(definition, canonicalIssue)
		if err != nil {
			return "", time.Time{}, err
		}
		if ok {
			return canonicalIssue, drawDate, nil
		}
		return canonicalIssue, time.Time{}, nil
	}

	issue, drawDate, ok, err := resolveLatestLocalDraw(definition, time.Now())
	if err != nil {
		return "", time.Time{}, err
	}
	if ok {
		return issue, drawDate, nil
	}
	return "", time.Time{}, nil
}

func resolveDrawDateForSave(definition Definition, issue string, expectedDrawDate time.Time, providerDrawDate time.Time) time.Time {
	if !providerDrawDate.IsZero() {
		if schedule, err := parseDrawSchedule(definition); err == nil {
			return schedule.atDate(providerDrawDate)
		}
		return providerDrawDate
	}
	if !expectedDrawDate.IsZero() {
		return expectedDrawDate
	}

	if issue != "" {
		localDrawDate, ok, err := resolveLocalDrawByIssue(definition, issue)
		if err == nil && ok {
			return localDrawDate
		}
	}

	return time.Time{}
}

func min(a int, b int) int {
	if a < b {
		return a
	}
	return b
}
