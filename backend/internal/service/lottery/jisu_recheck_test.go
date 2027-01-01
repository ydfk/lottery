package lottery

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	model "go-fiber-starter/internal/model/lottery"
	"go-fiber-starter/pkg/config"
	"go-fiber-starter/pkg/db"

	"github.com/google/uuid"
)

func TestJisuResponseStatus(t *testing.T) {
	for _, test := range []struct{ status, message string }{
		{"0", ""}, {`"0"`, ""}, {"201", "测试错误"}, {`"201"`, "测试错误"},
		{"null", "状态"}, {`"invalid"`, "状态"}, {"0.5", "状态"}, {"false", "状态"}, {"", "状态"},
	} {
		t.Run(test.status, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				field := ""
				if test.status != "" {
					field = `"status":` + test.status + ","
				}
				io.WriteString(w, `{`+field+`"msg":"测试错误","result":{"issueno":"2026151"}}`)
			}))
			defer server.Close()
			got, err := requestJisu(t.Context(), server.URL)
			if test.message == "" {
				if err != nil || got == nil {
					t.Fatalf("应接受成功状态 %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), test.message) || got != nil {
				t.Fatalf("应拒绝非成功响应，并说明原因 %v", err)
			}
		})
	}
}

func TestJisuRecheckOldYearEndTicket(t *testing.T) {
	for _, mode := range []string{"重判", "自动补判", "已有开奖", "日期不符", "暂无数据", "接口错误", "开奖前", "错期返回"} {
		t.Run(mode, func(t *testing.T) {
			def := setupHistoryRepair(t)
			if err := db.DB.AutoMigrate(&model.LotteryType{}); err != nil {
				t.Fatal(err)
			}
			if err := SeedLotteryTypes(); err != nil {
				t.Fatal(err)
			}
			owner := uuid.New()
			day := parseDrawDate("2026-12-31")
			rec := model.Recommendation{UserID: &owner, LotteryCode: def.Code, Issue: "2026153", DrawDate: &day,
				Entries: []model.RecommendationEntry{{RedNumbers: "04,08,15,21,26,33", BlueNumbers: "07"}}}
			if err := db.DB.Create(&rec).Error; err != nil {
				t.Fatal(err)
			}
			ticket := model.Ticket{UserID: &owner, LotteryCode: def.Code, Issue: rec.Issue, RecommendationID: &rec.Id, ManualDrawDate: &day, Status: TicketStatusPending, CostAmount: 12,
				Entries: []model.TicketEntry{
					{RedNumbers: "04,08,15,21,26,33", BlueNumbers: "07", Multiple: 3},
					{RedNumbers: "03,10,12,23,27,32", BlueNumbers: "13", Multiple: 3},
				}}
			if mode == "已有开奖" || mode == "自动补判" {
				ticket.ManualDrawDate = nil
			}
			if err := db.DB.Create(&ticket).Error; err != nil {
				t.Fatal(err)
			}
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if got := r.URL.Query().Get("issueno"); got != "2026151" {
					t.Errorf("应根据休市日历请求目标期次，收到 %s", got)
				}
				switch mode {
				case "暂无数据":
					io.WriteString(w, `{"status":"201","msg":"暂无数据","result":""}`)
				case "接口错误":
					io.WriteString(w, `{"status":"104","msg":"请求次数已用完","result":""}`)
				case "错期返回":
					io.WriteString(w, `{"status":"0","result":{"issueno":"2026150","opendate":"2026-12-31","number":"01 02 03 04 05 06","blue":"07"}}`)
				default:
					date := "2026-12-31"
					if mode == "日期不符" {
						date = "2026-12-29"
					}
					// 使用模拟号码验证倍数，不代表实际开奖。
					io.WriteString(w, `{"status":"0","result":{"issueno":"2026151","opendate":"`+date+`","number":"01 02 03 04 05 06","blue":"07","prize":[{"prizename":"六等奖","singlebonus":5}]}}`)
				}
			}))
			defer server.Close()
			config.Current.Jisu = config.JisuConfig{BaseURL: server.URL, AppKey: "test"}
			wantCalls := int32(1)
			if mode == "已有开奖" {
				legacyDraw(t, "2026151", "2026151", "2026-12-31", "07")
				wantCalls = 0
			}
			now := day.Add(22 * time.Hour)
			if mode == "开奖前" {
				now = day.Add(20 * time.Hour)
				wantCalls = 0
			}
			err := evaluateLoadedTicket(t.Context(), ticket, mode != "自动补判", now)
			if requests.Load() != wantCalls {
				t.Fatalf("请求次数 %d，预期 %d", requests.Load(), wantCalls)
			}
			got := querySingleTicketByUser(t, owner.String())
			if mode == "开奖前" {
				if err != nil || got.Status != TicketStatusPending || got.Issue != ticket.Issue {
					t.Fatal("开奖前应保留待开奖票据", err)
				}
				return
			}
			if mode == "暂无数据" || mode == "日期不符" || mode == "接口错误" || mode == "错期返回" {
				if err == nil || got.Issue != ticket.Issue || got.Status != TicketStatusPending || got.CheckedAt != nil {
					t.Fatalf("未确认开奖时不能迁移或判奖 %v %s %s", err, got.Issue, got.Status)
				}
				if mode == "接口错误" && !strings.Contains(err.Error(), "请求次数已用完") {
					t.Fatal(err)
				}
				return
			}
			if err != nil || got.Issue != "2026151" || got.Status != TicketStatusWon || got.PrizeAmount != 15 || got.CheckedAt == nil {
				t.Fatalf("未正确迁移并判奖 %v %s %s %.2f", err, got.Issue, got.Status, got.PrizeAmount)
			}
			if err := db.DB.First(&rec, "id = ?", rec.Id).Error; err != nil || rec.Issue != got.Issue || rec.CheckedAt == nil {
				t.Fatal("关联推荐未修正", err)
			}
			if stats := loadDashboardStats(def.Code, owner.String()); stats.TotalPrize != 15 || stats.TotalCost != 12 || stats.WonTickets != 1 {
				t.Fatal("统计未更新")
			}
		})
	}
}

func TestRecheckTicketStringStatusWithoutDrawDay(t *testing.T) {
	setupHistoryRepair(t)
	if err := db.DB.AutoMigrate(&model.LotteryType{}); err != nil {
		t.Fatal(err)
	}
	if err := SeedLotteryTypes(); err != nil {
		t.Fatal(err)
	}
	owner := uuid.New()
	ticket := model.Ticket{UserID: &owner, LotteryCode: "ssq", Issue: "2026151", Status: TicketStatusPending,
		Entries: []model.TicketEntry{{RedNumbers: "04,08,15,21,26,33", BlueNumbers: "07", Multiple: 3}}}
	if err := db.DB.Create(&ticket).Error; err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			io.WriteString(w, `{"status":"201","msg":"暂无数据","result":""}`)
			return
		}
		io.WriteString(w, `{"status":"0","result":{"issueno":"2026151","opendate":"2026-12-31","number":"01 02 03 04 05 06","blue":"08"}}`)
	}))
	defer server.Close()
	config.Current.Jisu = config.JisuConfig{BaseURL: server.URL, AppKey: "test"}
	if _, err := RecheckTicket(t.Context(), ticket.Id.String(), "", owner.String()); err == nil || requests.Load() != 1 {
		t.Fatal("单次重判不应重复请求", err)
	}
	got, err := RecheckTicket(t.Context(), ticket.Id.String(), "ssq", owner.String())
	if err != nil || got.Status != TicketStatusNotWon || got.CheckedAt == nil || got.DrawBlueNumbers != "08" || requests.Load() != 2 {
		t.Fatal("重试成功后应返回最新判奖状态和开奖号码", err)
	}
}
