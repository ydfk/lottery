package lottery

// MarketClosure 保存财政部年度公告的两个休市区间，起止日都含在内。
type MarketClosure struct {
	Year          int    `gorm:"primaryKey;autoIncrement:false"`
	SpringStart   string `gorm:"size:10"`
	SpringEnd     string `gorm:"size:10"`
	NationalStart string `gorm:"size:10"`
	NationalEnd   string `gorm:"size:10"`
	NoticeURL     string `gorm:"size:256"`
}
