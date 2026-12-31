package config

import (
	"os"
	"testing"
)

func TestLotteryConfigOverrides(t *testing.T) {
	previous, production := Current, IsProduction
	t.Cleanup(func() { Current, IsProduction = previous, production })
	defaults, err := os.ReadFile("../../config/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	if err := os.Mkdir("config", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("config/config.yaml", defaults, 0600); err != nil {
		t.Fatal(err)
	}
	local := `lotteries:
  - code: dlt
    officialVerification:
      cron: "0 45 22 * * *"
    drawSchedule:
      anchorIssue: "2026032"
  - code: ssq
    drawSchedule:
      weekdays: [4]
    sync:
      enabled: false
`
	if err := os.WriteFile("config/config.local.yaml", []byte(local), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Init(); err != nil {
		t.Fatal(err)
	}
	if len(Current.Lotteries) != 2 {
		t.Fatal("缺少彩种")
	}
	for _, rule := range Current.Lotteries {
		if !rule.Enabled || rule.Sync.Cron != "0 0 22 * * *" {
			t.Fatalf("%s 局部覆盖丢失默认同步或开奖计划", rule.Code)
		}
		if rule.Code == "dlt" && (!rule.Sync.Enabled || len(rule.DrawSchedule.Weekdays) != 3 || rule.RedCount != 5 || rule.DrawSchedule.AnchorIssue != "2026032" || rule.OfficialVerification == nil || rule.OfficialVerification.Cron != "0 45 22 * * *") {
			t.Fatal("大乐透覆盖配置错误")
		}
		if rule.Code == "ssq" && (rule.Sync.Enabled || rule.RedCount != 6 || len(rule.DrawSchedule.Weekdays) != 1 || rule.DrawSchedule.Weekdays[0] != 4) {
			t.Fatal("双色球应保留显式关闭")
		}
	}
}
