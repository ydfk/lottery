package lottery

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	model "go-fiber-starter/internal/model/lottery"
	"go-fiber-starter/pkg/db"
)

const welfareFixture = `{"state":0,"result":[{"name":"双色球","code":"2026060","red":"07,09,10,16,22,27","blue":"11","fyjCount":"11914320","fyjMoney":"5","prizegrades":[{"type":1,"typenum":"18","typemoney":"5502014"}]}]}`
const sportsFixture = `{"success":true,"value":{"list":[{"lotteryGameNum":"85","lotteryDrawNum":"26060","lotteryDrawResult":"22 28 30 31 34 01 05","prizeLevelList":[{"prizeLevel":"一等奖","stakeCount":"37","stakeAmount":"2,645,502"},{"prizeLevel":"一等奖(追加)","stakeCount":"1","stakeAmount":"2,116,402"},{"prizeLevel":"三等奖派奖","awardType":1,"stakeAmount":"3,333","stakeCount":"723"}]}]}}`

func parseWelfareDraw(body []byte, issue string) (*model.OfficialDraw, error) {
	page, err := parseWelfarePage(body)
	if err != nil {
		return nil, err
	}
	return page.lookup(model.DrawResult{LotteryCode: "ssq", Issue: issue})
}

func parseSportsDraw(body []byte, issue string) (*model.OfficialDraw, error) {
	page, err := parseSportsPage(body)
	if err != nil {
		return nil, err
	}
	return page.lookup(model.DrawResult{LotteryCode: "dlt", Issue: issue})
}

func TestOfficialDrawValidation(t *testing.T) {
	for _, invalid := range []string{
		strings.Replace(welfareFixture, "2026060", "2026061", 1),
		strings.Replace(welfareFixture, "07,09", "07,07", 1),
		strings.Replace(welfareFixture, "07,09", "a7,09", 1),
		strings.Replace(welfareFixture, "07,09", "34,09", 1),
		"<html>error</html>",
	} {
		if _, err := parseWelfareDraw([]byte(invalid), "2026060"); err == nil {
			t.Fatal("误接收无效的福彩公告")
		}
	}
	for _, invalid := range []string{strings.Replace(sportsFixture, "26060", "26061", 1), strings.Replace(sportsFixture, "01 05", "01 13", 1), strings.Replace(sportsFixture, "85", "86", 1)} {
		if _, err := parseSportsDraw([]byte(invalid), "2026060"); err == nil {
			t.Fatal("误接收无效的体彩公告")
		}
	}
}

func TestOfficialTicket(t *testing.T) {
	draw, err := parseSportsDraw([]byte(sportsFixture), "2026060")
	if err != nil || len(draw.Prizes) != 2 {
		t.Fatalf("解析体彩公告: %v", err)
	}
	ticket := model.Ticket{LotteryCode: "dlt", Issue: "26060", Status: TicketStatusNotWon, Entries: []model.TicketEntry{{RedNumbers: draw.RedNumbers, BlueNumbers: draw.BlueNumbers, IsAdditional: true, Multiple: 2}}}
	jisu := &model.OfficialDraw{RedNumbers: "01,02,03,04,05", BlueNumbers: "07,08"}
	result := compareTicket(ticket, draw, jisu)
	if !result.Different || *result.PrizeAmount != 2*(2645502+2116402) {
		t.Fatalf("追加奖金错误 %+v", result)
	}
	delete(draw.Prizes, "一等奖(追加)")
	if compareTicket(ticket, draw, jisu).PrizeAmount != nil {
		t.Fatal("缺失追加奖金应待确认")
	}
	draw, err = parseWelfareDraw([]byte(welfareFixture), "2026060")
	if err != nil {
		t.Fatal(err)
	}
	ticket = model.Ticket{LotteryCode: "ssq", Status: TicketStatusNotWon, Entries: []model.TicketEntry{{RedNumbers: "01,02,03,07,09,10", BlueNumbers: "12", Multiple: 3}}}
	jisu = &model.OfficialDraw{RedNumbers: draw.RedNumbers, BlueNumbers: draw.BlueNumbers}
	if result = compareTicket(ticket, draw, jisu); !result.Different || *result.PrizeAmount != 15 {
		t.Fatal("未识别当期福运奖")
	}
}

type officialTransport func(*http.Request) (*http.Response, error)

func (f officialTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestOfficialPersistenceAndFilters(t *testing.T) {
	setupImportTicketTestDB(t)
	previous := officialClient
	t.Cleanup(func() { officialClient = previous })
	body := welfareFixture
	officialClient = &http.Client{Transport: officialTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("issueStart") != "2026060" || r.URL.Host != "www.cwl.gov.cn" {
			t.Fatal("官方请求地址错误")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	draw := model.DrawResult{LotteryCode: "ssq", Issue: "2026060", RedNumbers: "01,02,03,04,05,06", BlueNumbers: "07"}
	if err := db.DB.Create(&draw).Error; err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := VerifyDraw(ctx, draw.Id); err != nil {
		t.Fatal(err)
	}
	page, err := QueryDrawResults(DrawQueryOptions{VerificationStatus: "mismatch", Issue: draw.Issue})
	if err != nil || page.Total != 1 || page.Items[0].Official == nil || page.Items[0].BlueNumbers != "07" {
		t.Fatalf("差异筛选或快照保存失败 %+v %v", page, err)
	}
	if detail, err := buildTicketDetail(db.DB, model.Ticket{LotteryCode: "ssq", Issue: draw.Issue}); err != nil || detail.Official == nil {
		t.Fatal("票据缺少核对结果")
	}
	body = "{}"
	stale, err := VerifyDraw(ctx, draw.Id)
	if err != nil || stale.VerificationStatus != "mismatch" || !stale.Official.RefreshFailed {
		t.Fatalf("失败时应保留差异 %+v %v", stale, err)
	}
	if !stale.UpdatedAt.Equal(draw.UpdatedAt) {
		t.Fatal("核对不应修改原同步时间")
	}
}

func TestOfficialMigrationAndResync(t *testing.T) {
	setupImportTicketTestDB(t)
	draw := model.DrawResult{LotteryCode: "ssq", Issue: "2026060", RedNumbers: "01,02,03,04,05,06", BlueNumbers: "07", RawPayload: "{}"}
	if err := db.DB.Create(&draw).Error; err != nil {
		t.Fatal(err)
	}
	// 还原旧库的开奖表结构，仅在独立的内存数据库中运行。
	for _, statement := range []string{
		"DROP INDEX idx_draw_results_verification_status",
		"ALTER TABLE draw_results DROP COLUMN verification_status",
		"ALTER TABLE draw_results DROP COLUMN verification_message",
		"ALTER TABLE draw_results DROP COLUMN verification_attempt",
		"ALTER TABLE draw_results DROP COLUMN official",
	} {
		if err := db.DB.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.DB.AutoMigrate(&model.DrawResult{}); err != nil {
		t.Fatal(err)
	}
	pending, err := QueryDrawResults(DrawQueryOptions{VerificationStatus: "pending"})
	if err != nil || pending.Total != 1 || pending.Items[0].Id != draw.Id || pending.Items[0].RawPayload != "{}" {
		t.Fatalf("迁移后旧记录异常 %v", err)
	}
	previous := officialClient
	t.Cleanup(func() { officialClient = previous })
	body := "{}"
	officialClient = &http.Client{Transport: officialTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	ctx := context.Background()
	failed, err := VerifyDraw(ctx, draw.Id)
	if err != nil || failed.Official != nil || failed.VerificationStatus != "unavailable" {
		t.Fatal("首次失败不得标记为差异", err)
	}
	body = welfareFixture
	if checked, err := VerifyDraw(ctx, draw.Id); err != nil || checked.VerificationStatus != "mismatch" {
		t.Fatal("未识别错号")
	}
	lotteryType := model.LotteryType{Code: "ssq", RedCount: 6, BlueCount: 1}
	item := map[string]any{"issueno": "2026060", "number": "07 09 10 16 22 27", "blue": "11", "prize": []any{map[string]any{"prizename": "1", "num": 18, "singlebonus": 5502014}}}
	if _, _, err := saveDrawItem(lotteryType, item, saveDrawOptions{}); err != nil {
		t.Fatal(err)
	}
	partial, err := QueryDrawResults(DrawQueryOptions{VerificationStatus: "partial"})
	if err != nil || partial.Total != 1 || partial.Items[0].Official == nil || len(partial.Items[0].PrizeDetails) != 1 {
		t.Fatalf("更正号码后未刷新核对结果 %+v %v", partial, err)
	}
	if err := verifyOfficial(ctx, &draw); err == nil {
		t.Fatal("旧版本的核对覆盖了最新结果")
	}
}

func TestOfficialPrizeComparison(t *testing.T) {
	official := newOfficialDraw("中国福彩网", []int{1, 2, 3, 4, 5, 6}, []int{7})
	draw := model.DrawResult{LotteryCode: "ssq", RedNumbers: "06,05,04,03,02,01", BlueNumbers: "07"}
	for _, name := range []string{"一等奖", "二等奖", "三等奖", "四等奖", "五等奖", "六等奖"} {
		official.Prizes[name] = model.OfficialPrize{WinnerCount: 3, SingleBonus: 5}
		draw.PrizeDetails = append(draw.PrizeDetails, model.DrawPrize{PrizeName: name, WinnerCount: 3, SingleBonus: 5})
	}
	if compareOfficial(draw, official) != "matched" {
		t.Fatal(official.Differences)
	}
	draw.PrizeDetails = append(draw.PrizeDetails, model.DrawPrize{PrizeName: "未识别奖级"})
	if compareOfficial(draw, official) != "partial" {
		t.Fatal("遗漏接口独有奖级")
	}
	draw.PrizeDetails = draw.PrizeDetails[:6]
	draw.PrizeDetails[0].SingleBonus++
	if compareOfficial(draw, official) != "mismatch" {
		t.Fatal("遗漏单注奖金差异")
	}
	draw.PrizeDetails[0].SingleBonus--
	draw.PrizeDetails[0].WinnerCount++
	if compareOfficial(draw, official) != "mismatch" {
		t.Fatal("遗漏注数差异")
	}
	draw.PrizeDetails = nil
	if compareOfficial(draw, official) != "partial" {
		t.Fatal("奖级缺失误报一致")
	}
}

func TestOfficialLive(t *testing.T) {
	if os.Getenv("LOTTERY_TEST_OFFICIAL") != "1" {
		t.Skip("需要显式开启官方渠道联调")
	}
	for _, code := range []string{"ssq", "dlt"} {
		draw, err := fetchOfficialDraw(context.Background(), model.DrawResult{LotteryCode: code, Issue: "2026060"})
		if err != nil {
			t.Errorf("%s: %v", code, err)
			continue
		}
		if code == "ssq" && (draw.RedNumbers != "07,09,10,16,22,27" || draw.BlueNumbers != "11" || draw.Prizes["一等奖"].WinnerCount != 18 || draw.Prizes["福运奖"].SingleBonus != 5) {
			t.Error("福彩公告与样本不符")
		}
		if code == "dlt" && (draw.RedNumbers != "22,28,30,31,34" || draw.BlueNumbers != "01,05" || draw.Prizes["一等奖"].WinnerCount != 37 || draw.Prizes["一等奖(追加)"].SingleBonus != 2116402) {
			t.Error("体彩公告与样本不符")
		}
	}
}
