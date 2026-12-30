package lottery

import (
	"context"
	"encoding/json"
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

func fetchOfficialDraw(ctx context.Context, code, issue string) (*model.OfficialDraw, error) {
	issue = normalizeIssueByCode(code, issue)
	if len(issue) != 7 || !strings.HasPrefix(issue, "20") || !isDigits(issue) {
		return nil, fmt.Errorf("期号无效")
	}
	var endpoint, referer string
	switch code {
	case "ssq":
		endpoint = "https://www.cwl.gov.cn/cwl_admin/front/cwlkj/search/kjxx/findDrawNotice?name=ssq&issueCount=&issueStart=" + issue + "&issueEnd=" + issue + "&dayStart=&dayEnd=&pageNo=1&pageSize=30&week=&systemType=PC"
		referer = "https://www.cwl.gov.cn/ygkj/wqkjgg/ssq/"
	case "dlt":
		term := formatRemoteIssue(code, issue)
		endpoint = "https://webapi.sporttery.cn/gateway/lottery/getHistoryPageListV1.qry?gameNo=85&provinceId=0&pageSize=30&isVerify=1&pageNo=1&startTerm=" + term + "&endTerm=" + term
		referer = "https://www.lottery.gov.cn/"
	default:
		return nil, fmt.Errorf("不支持该彩种的官方核对")
	}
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
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if code == "ssq" {
		return parseWelfareDraw(body, issue)
	}
	return parseSportsDraw(body, issue)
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

func parseWelfareDraw(body []byte, issue string) (*model.OfficialDraw, error) {
	var response struct {
		State  *int
		Result []struct {
			Name, Code, Red, Blue, FyjCount, FyjMoney string
			PrizeGrades                               []struct {
				Type               int
				TypeNum, TypeMoney string
			}
		}
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, err
	}
	if response.State == nil || *response.State != 0 {
		return nil, fmt.Errorf("福彩查询失败")
	}
	for _, item := range response.Result {
		if item.Name != "双色球" || item.Code != issue {
			continue
		}
		red, blue := officialNumbers(item.Red), officialNumbers(item.Blue)
		if len(blue) != 1 || !isValidSSQEntry(red, blue[0]) {
			return nil, fmt.Errorf("福彩开奖号码无效")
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
		return draw, nil
	}
	return nil, fmt.Errorf("福彩未返回指定期号")
}

func parseSportsDraw(body []byte, issue string) (*model.OfficialDraw, error) {
	var response struct {
		Success bool
		Value   struct {
			List []struct {
				LotteryGameNum, LotteryDrawNum, LotteryDrawResult string
				PrizeLevelList                                    []struct {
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
	for _, item := range response.Value.List {
		if item.LotteryGameNum != "85" || normalizeIssueByCode("dlt", item.LotteryDrawNum) != issue {
			continue
		}
		balls := officialNumbers(item.LotteryDrawResult)
		if len(balls) != 7 || !isValidDLTEntry(balls[:5], balls[5:]) {
			return nil, fmt.Errorf("体彩开奖号码无效")
		}
		draw := newOfficialDraw("中国体彩网", balls[:5], balls[5:])
		for _, grade := range item.PrizeLevelList {
			// 活动派奖有额外参与条件，不计入常规投注。
			if grade.AwardType == 0 && !strings.Contains(grade.PrizeLevel, "派奖") {
				addOfficialPrize(draw, grade.PrizeLevel, grade.StakeCount, grade.StakeAmount)
			}
		}
		return draw, nil
	}
	return nil, fmt.Errorf("体彩未返回指定期号")
}
