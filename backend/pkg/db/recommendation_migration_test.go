package db

import (
	"testing"

	model "go-fiber-starter/internal/model/lottery"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func TestHistoricalRecommendationsSurviveIndexUpgradeAndRestart(t *testing.T) {
	previous := DB
	t.Cleanup(func() { DB = previous })
	var err error
	DB, err = gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := DB.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	if err := DB.Exec("CREATE TABLE recommendations (id uuid PRIMARY KEY, user_id uuid, lottery_code text, issue text)").Error; err != nil {
		t.Fatal(err)
	}
	if err := DB.Exec("CREATE UNIQUE INDEX idx_recommendations_user_lottery_issue ON recommendations(user_id,lottery_code,issue)").Error; err != nil {
		t.Fatal(err)
	}
	user := uuid.New()
	if err := DB.Exec("INSERT INTO recommendations(id,user_id,lottery_code,issue) VALUES(?,?,?,?)", uuid.New(), user, "dlt", "2026113").Error; err != nil {
		t.Fatal(err)
	}
	if err := autoMigrate(); err != nil {
		t.Fatal(err)
	}
	duplicate := model.Recommendation{UserID: &user, LotteryCode: "dlt", Issue: "2026113", HistoricalDuplicate: true}
	if err := DB.Create(&duplicate).Error; err != nil {
		t.Fatal(err)
	}
	if err := autoMigrate(); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := DB.Model(&model.Recommendation{}).Count(&count).Error; err != nil || count != 2 {
		t.Fatalf("重启后推荐记录丢失 %d %v", count, err)
	}
	if err := DB.Create(&model.Recommendation{UserID: &user, LotteryCode: "dlt", Issue: "2026113"}).Error; err == nil {
		t.Fatal("普通推荐仍应防重复")
	}
}
