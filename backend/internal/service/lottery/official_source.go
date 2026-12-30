package lottery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	model "go-fiber-starter/internal/model/lottery"
)

var officialClient = &http.Client{
	Timeout:       7 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

var errNoOfficialIssue = errors.New("官方未返回指定期号")

func validOfficialIssue(issue string) bool {
	return len(issue) == 7 && strings.HasPrefix(issue, "20") && isDigits(issue)
}

func fetchOfficialDraw(ctx context.Context, draw model.DrawResult) (*model.OfficialDraw, error) {
	issue := normalizeIssueByCode(draw.LotteryCode, draw.Issue)
	if draw.LotteryCode == "ssq" && !draw.DrawDate.IsZero() {
		date := draw.DrawDate.In(time.Local).Format(time.DateOnly)
		page, err := fetchWelfareDates(ctx, date, date)
		if err != nil {
			return nil, err
		}
		return page.lookup(draw)
	}
	start, end := issue, issue
	if draw.LotteryCode == "dlt" && !draw.DrawDate.IsZero() {
		center := resolveValue(providerIssue(draw), issue)
		start, end = sportsWindow(center, center)
	}
	page, err := fetchOfficialPage(ctx, draw.LotteryCode, start, end)
	if err != nil {
		return nil, err
	}
	return page.lookup(draw)
}

// 体彩接口仅按期号筛选，前后预留余量，以公告中的实际开奖日期定位。
func sportsWindow(start, end string) (string, string) {
	if !sameOfficialPage(start, end) {
		return start, end
	}
	first, _ := strconv.Atoi(start[4:])
	last, _ := strconv.Atoi(end[4:])
	padding := (officialPageSize - (last - first + 1)) / 2
	return fmt.Sprintf("%s%03d", start[:4], max(1, first-padding)), fmt.Sprintf("%s%03d", end[:4], min(999, last+padding))
}

const welfareNoticeURL = "https://www.cwl.gov.cn/cwl_admin/front/cwlkj/search/kjxx/findDrawNotice?name=ssq&issueCount="
const welfareNoticeOptions = "&pageNo=1&pageSize=30&week=&systemType=PC"
const welfareReferer = "https://www.cwl.gov.cn/ygkj/wqkjgg/ssq/"

func fetchWelfareDates(ctx context.Context, start, end string) (officialPage, error) {
	endpoint := welfareNoticeURL + "&issueStart=&issueEnd=&dayStart=" + start + "&dayEnd=" + end + welfareNoticeOptions
	return requestOfficialPage(ctx, "ssq", endpoint, welfareReferer)
}

func fetchOfficialPage(ctx context.Context, code, start, end string) (officialPage, error) {
	if !validOfficialIssue(start) || !validOfficialIssue(end) || start > end {
		return nil, fmt.Errorf("期号无效")
	}
	var endpoint, referer string
	switch code {
	case "ssq":
		endpoint = welfareNoticeURL + "&issueStart=" + start + "&issueEnd=" + end + "&dayStart=&dayEnd=" + welfareNoticeOptions
		referer = welfareReferer
	case "dlt":
		endpoint = "https://webapi.sporttery.cn/gateway/lottery/getHistoryPageListV1.qry?gameNo=85&provinceId=0&pageSize=30&isVerify=1&pageNo=1&startTerm=" + formatRemoteIssue(code, start) + "&endTerm=" + formatRemoteIssue(code, end)
		referer = "https://www.lottery.gov.cn/"
	default:
		return nil, fmt.Errorf("不支持该彩种的官方核对")
	}
	return requestOfficialPage(ctx, code, endpoint, referer)
}

func requestOfficialPage(ctx context.Context, code, endpoint, referer string) (officialPage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Lottery/1.0 (draw verification)")
	req.Header.Set("Referer", referer)
	req.Header.Set("Accept", "application/json")
	resp, err := officialClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("开奖公告 HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	if code == "ssq" {
		return parseWelfarePage(body)
	}
	return parseSportsPage(body)
}

type officialEntry struct {
	date string
	draw *model.OfficialDraw
}

type officialPage map[string]officialEntry

type issueProposal struct {
	officialIssueConflict
	official model.OfficialDraw
}

func (p issueProposal) Unwrap() error { return p.officialIssueConflict }

type officialIssueConflict string

func (conflict officialIssueConflict) Error() string { return string(conflict) }

func (page officialPage) lookup(draw model.DrawResult) (*model.OfficialDraw, error) {
	issue := normalizeIssueByCode(draw.LotteryCode, draw.Issue)
	if !draw.DrawDate.IsZero() {
		date := draw.DrawDate.In(time.Local).Format(time.DateOnly)
		var onDate string
		for candidate, entry := range page {
			if entry.date != date {
				continue
			}
			if onDate != "" {
				return nil, fmt.Errorf("同一彩种和开奖日出现多个期号")
			}
			onDate = candidate
		}
		if onDate == "" {
			if entry, ok := page[issue]; ok && entry.date != "" {
				return nil, officialIssueConflict(fmt.Sprintf("第 %s 期本地开奖日为 %s，官方公告为 %s，未跨日期判奖。", issue, date, entry.date))
			}
			return nil, errNoOfficialIssue
		}
		if onDate != issue {
			// 同一日期只用于确认错期，不能将另一期的奖金用于本期票据。
			other := page[onDate].draw
			if other == nil {
				return nil, fmt.Errorf("官方开奖号码无效")
			}
			comparison := "不同"
			if other.RedNumbers == formatNumbers(parseCSVNumbers(draw.RedNumbers)) && other.BlueNumbers == formatNumbers(parseCSVNumbers(draw.BlueNumbers)) {
				comparison = "一致"
			}
			conflict := officialIssueConflict(fmt.Sprintf("本地为第 %s 期，%s 官方公告为第 %s 期，开奖号码%s。", issue, date, onDate, comparison))
			if len(other.Prizes) == 0 || onDate[:4] != date[:4] {
				return nil, conflict
			}
			candidate := *other
			candidate.CorrectedIssue = onDate
			candidate.CorrectionDate = date
			return nil, issueProposal{conflict, candidate}
		}
	}
	entry, ok := page[issue]
	if !ok {
		return nil, errNoOfficialIssue
	}
	if entry.draw == nil {
		return nil, fmt.Errorf("官方开奖号码无效")
	}
	snapshot := *entry.draw
	return &snapshot, nil
}

func officialDate(value string) string {
	if len(value) >= 10 {
		if _, err := time.Parse(time.DateOnly, value[:10]); err == nil {
			return value[:10]
		}
	}
	return ""
}

func officialNumbers(value string) []int {
	var numbers []int
	for _, token := range strings.Fields(strings.ReplaceAll(value, ",", " ")) {
		if len(token) > 2 || !isDigits(token) {
			return nil
		}
		number, _ := strconv.Atoi(token)
		numbers = append(numbers, number)
	}
	return numbers
}

func newOfficialDraw(source string, red, blue []int) *model.OfficialDraw {
	return &model.OfficialDraw{
		Source: source, CheckedAt: time.Now(), RedNumbers: formatNumbers(red), BlueNumbers: formatNumbers(blue),
		Prizes: make(map[string]model.OfficialPrize), Differences: []string{},
	}
}

func addOfficialPrize(draw *model.OfficialDraw, name, count, bonus string) {
	winners, err := strconv.Atoi(strings.ReplaceAll(count, ",", ""))
	if err != nil || winners < 0 {
		return
	}
	// 两个官方渠道的单注奖金均以整元公布，缺失值不能当作零元。
	amount, err := strconv.Atoi(strings.ReplaceAll(bonus, ",", ""))
	if err != nil || amount < 0 || (winners > 0 && amount == 0) {
		return
	}
	draw.Prizes[name] = model.OfficialPrize{WinnerCount: winners, SingleBonus: float64(amount)}
}

func parseWelfarePage(body []byte) (officialPage, error) {
	var response struct {
		State   *int
		Message string
		Result  []struct {
			Name, Code, Date, Red, Blue, FyjCount, FyjMoney string
			PrizeGrades                                     []struct {
				Type               int
				TypeNum, TypeMoney string
			}
		}
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, err
	}
	if response.State != nil && *response.State == 1 && strings.Contains(response.Message, "没有查到数据") {
		return nil, errNoOfficialIssue
	}
	if response.State == nil || *response.State != 0 {
		return nil, fmt.Errorf("福彩查询失败")
	}
	page := officialPage{}
	for _, item := range response.Result {
		if item.Name != "双色球" || !validOfficialIssue(item.Code) {
			continue
		}
		red, blue := officialNumbers(item.Red), officialNumbers(item.Blue)
		if len(blue) != 1 || !isValidSSQEntry(red, blue[0]) {
			page[item.Code] = officialEntry{}
			continue
		}
		draw := newOfficialDraw("中国福彩网", red, blue)
		for _, grade := range item.PrizeGrades {
			if grade.Type >= 1 && grade.Type <= 6 {
				addOfficialPrize(draw, normalizePrizeName(strconv.Itoa(grade.Type)), grade.TypeNum, grade.TypeMoney)
			}
		}
		if parseFloat(item.FyjMoney) > 0 {
			addOfficialPrize(draw, "福运奖", item.FyjCount, item.FyjMoney)
		}
		page[item.Code] = officialEntry{date: officialDate(item.Date), draw: draw}
	}
	return page, nil
}

func parseSportsPage(body []byte) (officialPage, error) {
	var response struct {
		Success bool
		Value   struct {
			List []struct {
				LotteryGameNum, LotteryDrawNum, LotteryDrawTime, LotteryDrawResult string
				PrizeLevelList                                                     []struct {
					AwardType                           int
					PrizeLevel, StakeCount, StakeAmount string
				}
			}
		}
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, err
	}
	if !response.Success {
		return nil, fmt.Errorf("体彩查询失败")
	}
	page := officialPage{}
	for _, item := range response.Value.List {
		issue := normalizeIssueByCode("dlt", item.LotteryDrawNum)
		if item.LotteryGameNum != "85" || !validOfficialIssue(issue) {
			continue
		}
		balls := officialNumbers(item.LotteryDrawResult)
		if len(balls) != 7 || !isValidDLTEntry(balls[:5], balls[5:]) {
			page[issue] = officialEntry{}
			continue
		}
		draw := newOfficialDraw("中国体彩网", balls[:5], balls[5:])
		for _, grade := range item.PrizeLevelList {
			// 活动派奖有额外参与条件，不计入常规投注。
			if grade.AwardType == 0 && !strings.Contains(grade.PrizeLevel, "派奖") {
				addOfficialPrize(draw, grade.PrizeLevel, grade.StakeCount, grade.StakeAmount)
			}
		}
		page[issue] = officialEntry{date: officialDate(item.LotteryDrawTime), draw: draw}
	}
	return page, nil
}
