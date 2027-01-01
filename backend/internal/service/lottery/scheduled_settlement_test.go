package lottery

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	model "go-fiber-starter/internal/model/lottery"
	"go-fiber-starter/pkg/config"
	"go-fiber-starter/pkg/db"

	"github.com/google/uuid"
	"github.com/robfig/cron/v3"
)

func TestCompensationSettlesPendingWithCachedDraw(t *testing.T) {
	def := setupHistoryRepair(t)
	draw := legacyDraw(t, "2026150", "2026150", "2026-12-29", "03")
	config.Current.Jisu = config.JisuConfig{}
	owner := uuid.New()
	rec := model.Recommendation{UserID: &owner, LotteryCode: def.Code, Issue: draw.Issue, DrawDate: &draw.DrawDate,
		Entries: []model.RecommendationEntry{{RedNumbers: draw.RedNumbers, BlueNumbers: "03"}}}
	if err := db.DB.Create(&rec).Error; err != nil {
		t.Fatal(err)
	}
	ticket := model.Ticket{UserID: &owner, LotteryCode: def.Code, Issue: draw.Issue, Status: TicketStatusPending,
		Entries: []model.TicketEntry{{RedNumbers: draw.RedNumbers, BlueNumbers: "03", Multiple: 2}}}
	if err := db.DB.Create(&ticket).Error; err != nil {
		t.Fatal(err)
	}
	if err := compensateDefinitionDrawPrize(t.Context(), def, draw.DrawDate); err != nil {
		t.Fatal(err)
	}
	got := querySingleTicketByUser(t, owner.String())
	if got.Status != TicketStatusWon || got.CheckedAt == nil || got.PrizeAmount != 200000 || got.Entries[0].PrizeAmount != 200000 {
		t.Fatalf("有奖级的开奖仍需补判，得到 %s / %.2f", got.Status, got.PrizeAmount)
	}
	if err := db.DB.First(&rec, "id = ?", rec.Id).Error; err != nil || rec.CheckedAt == nil || rec.PrizeAmount != 100000 {
		t.Fatalf("推荐未补判 %v", err)
	}
	if err := compensateDefinitionDrawPrize(t.Context(), def, draw.DrawDate); err != nil {
		t.Fatal(err)
	}
	again := querySingleTicketByUser(t, owner.String())
	if again.CheckedAt == nil || !again.CheckedAt.Equal(*got.CheckedAt) {
		t.Fatal("已有结论的票据不应重复更新判奖时间")
	}
}

func TestLatestDrawSettlesLegacyPurchaseOnArrival(t *testing.T) {
	setupHistoryRepair(t)
	config.Current.Lotteries[1].DrawSchedule = config.LotteryDrawScheduleConfig{
		Weekdays: []int{1, 3, 6}, Time: "21:30", AnchorIssue: "2026030", AnchorDate: "2026-03-23",
	}
	if err := db.DB.AutoMigrate(&model.LotteryType{}); err != nil {
		t.Fatal(err)
	}
	if err := SeedLotteryTypes(); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"status":0,"result":{"issueno":"26150","opendate":"2026-12-30","number":"01 02 03 04 05","refernumber":"06 07"}}`)
	}))
	defer server.Close()
	config.Current.Jisu = config.JisuConfig{BaseURL: server.URL, AppKey: "test"}
	owner, other := uuid.New(), uuid.New()
	day := parseDrawDate("2026-12-30")
	previous := model.DrawResult{LotteryCode: "dlt", Issue: "26150", DrawDate: day}
	if err := db.DB.Create(&previous).Error; err != nil {
		t.Fatal(err)
	}
	rec := model.Recommendation{UserID: &owner, LotteryCode: "dlt", Issue: "2026151", DrawDate: &day,
		Entries: []model.RecommendationEntry{{RedNumbers: "11,12,13,14,15", BlueNumbers: "08,09"}}}
	if err := db.DB.Create(&rec).Error; err != nil {
		t.Fatal(err)
	}
	ticket := model.Ticket{UserID: &owner, LotteryCode: "dlt", Issue: rec.Issue, RecommendationID: &rec.Id, Status: TicketStatusPending,
		Entries: []model.TicketEntry{{RedNumbers: "11,12,13,14,15", BlueNumbers: "08,09"}}}
	if err := db.DB.Create(&ticket).Error; err != nil {
		t.Fatal(err)
	}
	unrelated := model.Ticket{UserID: &other, LotteryCode: "dlt", Issue: rec.Issue, Status: TicketStatusPending,
		Entries: []model.TicketEntry{{RedNumbers: "11,12,13,14,15", BlueNumbers: "06,07"}}}
	if err := db.DB.Create(&unrelated).Error; err != nil {
		t.Fatal(err)
	}
	result, err := SyncLatestDraw(t.Context(), "dlt", "")
	if err != nil || result.Draw == nil || result.Draw.Id != previous.Id || result.Issue != "2026150" {
		t.Fatalf("开奖未同步 %v", err)
	}
	got := querySingleTicketByUser(t, owner.String())
	if got.Status != TicketStatusNotWon || got.CheckedAt == nil || got.Issue != result.Issue {
		t.Fatalf("旧推荐购买未随开奖判奖 %s / %s", got.Issue, got.Status)
	}
	if err := db.DB.First(&rec, "id = ?", rec.Id).Error; err != nil || rec.CheckedAt == nil || rec.Issue != result.Issue {
		t.Fatalf("推荐错期 %v", err)
	}
	if got := querySingleTicketByUser(t, other.String()); got.Status != TicketStatusPending || got.Issue != unrelated.Issue {
		t.Fatal("不能移动没有日期依据的其他票据")
	}
}

func TestScheduledJisuSettlesAndCompensatesLateDraw(t *testing.T) {
	for _, delayed := range []bool{false, true} {
		t.Run(map[bool]string{true: "延迟开奖", false: "正常开奖"}[delayed], func(t *testing.T) {
			def := setupHistoryRepair(t)
			config.Current.Lotteries[0].Sync = config.LotterySyncRuleConfig{Enabled: true, Cron: "0 0 22 * * *"}
			if err := db.DB.AutoMigrate(&model.LotteryType{}); err != nil {
				t.Fatal(err)
			}
			if err := SeedLotteryTypes(); err != nil {
				t.Fatal(err)
			}
			evening := time.Date(2026, 12, 29, 22, 0, 0, 0, time.Local)
			winner, loser := uuid.New(), uuid.New()
			for owner, blue := range map[uuid.UUID]string{winner: "03", loser: "10"} {
				ticket := model.Ticket{UserID: &owner, LotteryCode: "ssq", Issue: "2026150",
					Status: TicketStatusPending, ManualDrawDate: &evening, CostAmount: 4,
					Entries: []model.TicketEntry{{RedNumbers: "01,02,03,04,06,08", BlueNumbers: blue, Multiple: 2}}}
				if err := db.DB.Create(&ticket).Error; err != nil {
					t.Fatal(err)
				}
			}
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := requests.Add(1)
				issue := r.URL.Query().Get("issueno")
				if n == 1 && issue != "" || n == 2 && issue != "2026150" {
					t.Errorf("不正确的请求期号 %q", issue)
				}
				if n == 1 && delayed {
					io.WriteString(w, `{"status":0,"result":{"issueno":"2026149","opendate":"2026-12-27","number":"05 07 15 18 27 32","blue":"10"}}`)
					return
				}
				io.WriteString(w, `{"status":"0","result":{"issueno":"2026150","opendate":"2026-12-29","number":"05 07 15 18 27 32","blue":"03","prize":[{"prizename":"六等奖","singlebonus":5}]}}`)
			}))
			defer server.Close()
			config.Current.Jisu = config.JisuConfig{BaseURL: server.URL, AppKey: "test"}

			scheduler := cron.New(cron.WithSeconds())
			registerSyncJobs(t.Context(), scheduler, func() time.Time { return evening })
			jobs := scheduler.Entries()
			if len(jobs) != 1 || !jobs[0].Schedule.Next(evening.Add(-time.Minute)).Equal(evening) {
				t.Fatal("只启用双色球时，应只注册一个 22:00 极速任务")
			}
			jobs[0].Job.Run()
			if requests.Load() != 1 {
				t.Fatal("每日检查只需请求一次极速数据")
			}
			if delayed {
				if got := querySingleTicketByUser(t, loser.String()); got.Status != TicketStatusPending || got.CheckedAt != nil {
					t.Fatal("上一期的号码不能用于当期判奖")
				}
				if err := compensateDefinitionDrawPrize(t.Context(), def, evening); err != nil || requests.Load() != 2 {
					t.Fatalf("延迟开奖补偿失败 %v", err)
				}
			}
			if got := querySingleTicketByUser(t, winner.String()); got.Status != TicketStatusWon || got.PrizeAmount != 10 || got.CheckedAt == nil {
				t.Fatalf("中奖结果未保存 %s / %.2f", got.Status, got.PrizeAmount)
			}
			if got := querySingleTicketByUser(t, loser.String()); got.Status != TicketStatusNotWon || got.PrizeAmount != 0 || got.CheckedAt == nil {
				t.Fatalf("未中奖票未判奖 %s", got.Status)
			}
			if stats := loadDashboardStats("ssq", winner.String()); stats.WonTickets != 1 || stats.TotalPrize != 10 || stats.TotalCost != 4 {
				t.Fatal("判奖后统计未更新")
			}
		})
	}
}

func TestLatestDrawWithoutIssueCannotBorrowWrongDate(t *testing.T) {
	setupHistoryRepair(t)
	game := model.LotteryType{Code: "ssq", RedCount: 6, BlueCount: 1}
	item := map[string]any{"opendate": "2026-12-27", "number": "05 07 15 18 27 32", "blue": "10"}
	options := saveDrawOptions{ExpectedIssue: "2026150", ExpectedDrawDate: parseDrawDate("2026-12-29")}
	if saved, _, err := saveDrawItem(game, item, options); err != nil || saved {
		t.Fatalf("无期号的旧数据不能写入当期 %v", err)
	}
}

func TestCompensationNumbersBeforeMissingPrizeRequest(t *testing.T) {
	def := setupHistoryRepair(t)
	day := parseDrawDate("2026-12-29")
	draw := model.DrawResult{LotteryCode: def.Code, Issue: "2026150", DrawDate: day, RedNumbers: "05,07,15,18,27,32", BlueNumbers: "03", Source: "jisuapi"}
	if err := db.DB.Create(&draw).Error; err != nil {
		t.Fatal(err)
	}
	owner := uuid.New()
	ticket := model.Ticket{UserID: &owner, LotteryCode: def.Code, Issue: draw.Issue, Status: TicketStatusPending,
		Entries: []model.TicketEntry{{RedNumbers: "01,02,03,04,06,08", BlueNumbers: "10", Multiple: 1}}}
	if err := db.DB.Create(&ticket).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.AutoMigrate(&model.LotteryType{}); err != nil {
		t.Fatal(err)
	}
	if err := SeedLotteryTypes(); err != nil {
		t.Fatal(err)
	}
	config.Current.Jisu = config.JisuConfig{}
	if err := compensateDefinitionDrawPrize(t.Context(), def, day); err == nil {
		t.Fatal("不能把缺少凭据的奖级补查记录为成功")
	}
	if got := querySingleTicketByUser(t, owner.String()); got.Status != TicketStatusNotWon || got.CheckedAt == nil {
		t.Fatal("已有号码足以判断未中奖，不能因奖级补查失败继续待开奖")
	}
}
