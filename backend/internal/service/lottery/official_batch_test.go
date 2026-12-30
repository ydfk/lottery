package lottery

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	model "go-fiber-starter/internal/model/lottery"
	"go-fiber-starter/pkg/config"
	"go-fiber-starter/pkg/db"

	"github.com/google/uuid"
)

func stubOfficialPage(t *testing.T, response func(*http.Request) string) {
	t.Helper()
	previous := officialClient
	t.Cleanup(func() { officialClient = previous })
	officialClient = &http.Client{Transport: officialTransport(func(request *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response(request)))}, nil
	})}
}

func TestSSQProviderIssueAndDateSurviveCalendarDrift(t *testing.T) {
	setupImportTicketTestDB(t)
	config.Current.Lotteries[0].DrawSchedule = config.LotteryDrawScheduleConfig{
		Weekdays: []int{0, 2, 4}, Time: "21:30", AnchorIssue: "2026031", AnchorDate: "2026-03-22",
	}
	definition, _ := GetDefinition("ssq")
	evening := time.Date(2026, 12, 29, 22, 0, 0, 0, time.Local)
	estimate, date, _, err := resolveLatestLocalDraw(definition, evening)
	if err != nil || estimate != "2026150" {
		t.Fatalf("休市后期号错误 %s %v", estimate, err)
	}
	const oldEstimate = "2026152"
	item := map[string]any{"issueno": "2026150", "opendate": "2026-12-29", "number": "05 07 15 18 27 32", "blue": "03"}
	game := model.LotteryType{Code: "ssq", RedCount: 6, BlueCount: 1}
	saved, issue, err := saveDrawItem(game, item, saveDrawOptions{ExpectedIssue: oldEstimate, ExpectedDrawDate: date})
	if err != nil || !saved || issue != "2026150" {
		t.Fatalf("未保留原始期号 %s %v", issue, err)
	}
	if err := normalizeDrawResultDates(db.DB, definition); err != nil {
		t.Fatal(err)
	}
	actual, err := findSettlementDraw("ssq", issue)
	if err != nil || !actual.DrawDate.Equal(date) {
		t.Fatalf("重启后开奖日期错误 %v %v", actual, err)
	}

	legacy := *actual
	legacy.Id = uuid.New()
	legacy.Issue = oldEstimate
	if err := db.DB.Create(&legacy).Error; err != nil {
		t.Fatal(err)
	}
	stubOfficialPage(t, func(r *http.Request) string {
		if r.URL.Query().Get("dayStart") != "2026-12-29" || r.URL.Query().Get("dayEnd") != "2026-12-29" {
			t.Fatal("应按实际开奖日期核对")
		}
		return `{"state":0,"result":[{"name":"双色球","code":"2026150","red":"05,07,15,18,27,32","blue":"03","date":"2026-12-29(二)"}]}`
	})
	result, err := VerifyDraw(t.Context(), legacy.Id)
	if err != nil || result.VerificationStatus != verificationMismatch || !strings.Contains(result.VerificationMessage, "2026150 期，开奖号码一致") || result.Official != nil {
		t.Fatalf("未安全提示错期 %+v %v", result, err)
	}
	if _, err := SetIssueSettlement(uuid.NewString(), legacy.Id, SettlementRequest{Source: "official", CheckedAt: &date}); !errors.Is(err, ErrSettlementConflict) {
		t.Fatalf("错期记录不能采用其他期公告 %v", err)
	}
	page, err := QueryDrawResults(DrawQueryOptions{VerificationStatus: verificationMismatch})
	if err != nil || page.Total != 1 || page.Items[0].VerificationMessage != result.VerificationMessage {
		t.Fatalf("列表未保留错期说明 %v", err)
	}
}

func TestBatchPlanFiltersAndLimits(t *testing.T) {
	setupImportTicketTestDB(t)
	for n := 1; n <= 32; n++ {
		draw := model.DrawResult{LotteryCode: "ssq", Issue: fmt.Sprintf("2026%03d", n)}
		if err := db.DB.Create(&draw).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, draw := range []model.DrawResult{
		{LotteryCode: "ssq", Issue: "2025150", VerificationStatus: verificationUnavailable},
		{LotteryCode: "ssq", Issue: "2026033", VerificationStatus: verificationMatched},
		{LotteryCode: "ssq", Issue: "2026034", VerificationStatus: verificationMismatch},
		{LotteryCode: "dlt", Issue: "26035", VerificationStatus: verificationPartial},
	} {
		if err := db.DB.Create(&draw).Error; err != nil {
			t.Fatal(err)
		}
	}
	batches, err := PlanVerificationBatches(DrawQueryOptions{LotteryCode: "ssq", VerificationStatus: "pending", PageSize: 1})
	if err != nil || len(batches) != 2 || len(batches[0].IDs) != 30 || len(batches[1].IDs) != 2 {
		t.Fatalf("筛选全部未核对历史失败 %v %v", batches, err)
	}
	all, err := PlanVerificationBatches(DrawQueryOptions{})
	if err != nil || len(all) != 4 {
		t.Fatalf("应分开彩种和年份，包含已核对和已有差异记录 %v %v", all, err)
	}
	one, err := PlanVerificationBatches(DrawQueryOptions{LotteryCode: "dlt", Issue: "2026035"})
	if err != nil || len(one) != 1 || len(one[0].IDs) != 1 {
		t.Fatalf("大乐透期号兼容失败 %v", err)
	}
	stubOfficialPage(t, func(*http.Request) string { t.Fatal("无效批次不应访问官网"); return "" })
	for _, ids := range [][]uuid.UUID{
		nil, make([]uuid.UUID, 31), {uuid.New()}, {one[0].IDs[0], batches[0].IDs[0]},
		{batches[0].IDs[0], batches[1].IDs[1]}, {one[0].IDs[0], one[0].IDs[0]},
	} {
		if _, err := VerifyDrawBatch(t.Context(), VerificationBatch{IDs: ids}, ""); !errors.Is(err, ErrInvalidVerificationBatch) {
			t.Fatalf("错误接受无效批次 %v", err)
		}
	}
}

func TestBatchUsesOneRequestAndNeverSubstitutesNearbyIssue(t *testing.T) {
	setupImportTicketTestDB(t)
	for _, issue := range []string{"2026059", "2026060", "2026061", "2026062"} {
		draw := model.DrawResult{LotteryCode: "ssq", Issue: issue, RedNumbers: "07,09,10,16,22,27", BlueNumbers: "11"}
		if err := db.DB.Create(&draw).Error; err != nil {
			t.Fatal(err)
		}
	}
	plan, err := PlanVerificationBatches(DrawQueryOptions{})
	if err != nil || len(plan) != 1 {
		t.Fatal(err)
	}
	if err := db.DB.Model(&model.DrawResult{}).Where("issue = ?", "2026062").Update("verification_status", verificationMatched).Error; err != nil {
		t.Fatal(err)
	}
	calls := 0
	stubOfficialPage(t, func(r *http.Request) string {
		calls++
		if r.URL.Query().Get("issueStart") != "2026059" || r.URL.Query().Get("issueEnd") != "2026061" {
			t.Fatal("查询区间错误")
		}
		return strings.Replace(welfareFixture, `"result":[`, `"result":[{"name":"双色球","code":"2026061","red":"01,02,03,04,05,06","blue":"07"},`, 1)
	})
	counts, err := VerifyDrawBatch(t.Context(), plan[0], "")
	if err != nil || calls != 1 || !reflect.DeepEqual(*counts, VerificationCounts{Partial: 1, Mismatch: 1, Unavailable: 1, Skipped: 1}) {
		t.Fatalf("批量统计错误 %+v %v", counts, err)
	}
	absent, err := findSettlementDraw("ssq", "2026059")
	if err != nil || absent.Official != nil || !strings.Contains(absent.VerificationMessage, "2026059") {
		t.Fatal("缺期时不应存入其他期公告", err)
	}
}

func TestOfficialRangeLive(t *testing.T) {
	if os.Getenv("LOTTERY_TEST_OFFICIAL") != "1" {
		t.Skip("需要显式开启官方渠道联调")
	}
	legacy := model.DrawResult{
		LotteryCode: "ssq", Issue: "2026152", DrawDate: time.Date(2026, 12, 29, 21, 30, 0, 0, time.Local),
		RedNumbers: "05,07,15,18,27,32", BlueNumbers: "03", RawPayload: `{"issueno":"2026150"}`,
	}
	if other, err := fetchOfficialDraw(t.Context(), legacy); other != nil || !isOfficialIssueConflict(err) || !strings.Contains(err.Error(), "2026150 期，开奖号码一致") {
		t.Fatalf("未核实同日官方期号 %v", err)
	}
	for _, code := range []string{"ssq", "dlt"} {
		page, err := fetchOfficialPage(t.Context(), code, "2026121", "2026150")
		if err != nil {
			t.Fatal(err)
		}
		for _, issue := range []string{"2026121", "2026149"} {
			draw, err := page.lookup(model.DrawResult{LotteryCode: code, Issue: issue})
			if err != nil || len(draw.Prizes) == 0 {
				t.Fatalf("%s %s 官方区间未能解析 %v", code, issue, err)
			}
		}
		if code == "ssq" {
			draw, err := page.lookup(model.DrawResult{LotteryCode: code, Issue: "2026150"})
			if err != nil || draw.RedNumbers != "05,07,15,18,27,32" || draw.BlueNumbers != "03" {
				t.Fatalf("福彩 2026150 期公告不符 %v", err)
			}
			corrected := legacy
			corrected.Issue = "2026150"
			if compareAndComplete(corrected, draw) != verificationMatched || len(draw.SupplementedPrizes) != 6 {
				t.Fatalf("重新核对后未补齐双色球 2026150 期六个奖级 %v", draw.Differences)
			}
		}
	}
}

func TestBatchLegacyTimeAndConcurrentUpdate(t *testing.T) {
	setupImportTicketTestDB(t)
	var ids []uuid.UUID
	for _, issue := range []string{"2026059", "2026060"} {
		draw := model.DrawResult{LotteryCode: "ssq", Issue: issue, RedNumbers: "07,09,10,16,22,27", BlueNumbers: "11"}
		if err := db.DB.Create(&draw).Error; err != nil {
			t.Fatal(err)
		}
		ids = append(ids, draw.Id)
	}
	// 旧 SQLite 数据时间不带时区，不能用格式化后的时间字符串判断是否被修改。
	if err := db.DB.Exec("UPDATE draw_results SET updated_at = '2026-12-29 11:30:00'").Error; err != nil {
		t.Fatal(err)
	}
	calls := 0
	stubOfficialPage(t, func(*http.Request) string {
		calls++
		if err := db.DB.Model(&model.DrawResult{}).Where("id = ?", ids[0]).Update("blue_numbers", "04").Error; err != nil {
			t.Fatal(err)
		}
		return welfareFixture
	})
	counts, err := VerifyDrawBatch(t.Context(), VerificationBatch{IDs: ids, ApplyOfficial: true}, uuid.NewString())
	if err != nil || calls != 1 || counts.Skipped != 1 || counts.Partial != 1 || counts.Applied != 1 {
		t.Fatalf("单期更新不能中断后续核对 %+v %v", counts, err)
	}
	draw, err := findSettlementDraw("ssq", "2026059")
	if err != nil || draw.BlueNumbers != "04" || draw.Official != nil || draw.VerificationAttempt != nil {
		t.Fatal("过期批次覆盖了其他同步的结果", err)
	}
	if _, err := VerifyDraw(t.Context(), ids[1]); err != nil {
		t.Fatal("旧时间格式的记录反复核对失败", err)
	}
}
