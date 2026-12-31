package config

import (
	"os"

	"github.com/spf13/viper"
)

type Config struct {
	App          AppConfig
	Jwt          JwtConfig
	Database     DatabaseConfig
	Storage      StorageConfig
	Jisu         JisuConfig
	Compensation CompensationConfig `mapstructure:"compensation"`
	AI           AIConnectionConfig
	Vision       VisionConnectionConfig
	Passkey      PasskeyConfig
	Lotteries    []LotteryConfig `mapstructure:"lotteries"`
}

type AppConfig struct {
	Port string `mapstructure:"port"`
	Env  string `mapstructure:"env"`
}

type JwtConfig struct {
	Secret     string `mapstructure:"secret"`
	Expiration int    `mapstructure:"expiration"`
}

type DatabaseConfig struct {
	Driver       string `mapstructure:"driver"`
	Path         string `mapstructure:"path"`
	DSN          string `mapstructure:"dsn"`
	Host         string `mapstructure:"host"`
	Port         int    `mapstructure:"port"`
	User         string `mapstructure:"user"`
	Password     string `mapstructure:"password"`
	Name         string `mapstructure:"name"`
	SSLMode      string `mapstructure:"sslMode"`
	TimeZone     string `mapstructure:"timeZone"`
	MaxIdleConns int    `mapstructure:"maxIdleConns"`
	MaxOpenConns int    `mapstructure:"maxOpenConns"`
}

type StorageConfig struct {
	UploadDir string `mapstructure:"uploadDir"`
}

type JisuConfig struct {
	BaseURL        string `mapstructure:"baseURL"`
	AppKey         string `mapstructure:"appKey"`
	TimeoutSeconds int    `mapstructure:"timeoutSeconds"`
}

type CompensationConfig struct {
	Enabled bool                    `mapstructure:"enabled"`
	Jobs    []CompensationJobConfig `mapstructure:"jobs"`
}

type CompensationJobConfig struct {
	Name                 string `mapstructure:"name"`
	Type                 string `mapstructure:"type"`
	Enabled              bool   `mapstructure:"enabled"`
	Cron                 string `mapstructure:"cron"`
	TargetDateOffsetDays int    `mapstructure:"targetDateOffsetDays"`
}

type AIConnectionConfig struct {
	BaseURL         string `mapstructure:"baseURL"`
	APIKey          string `mapstructure:"apiKey"`
	TimeoutSeconds  int    `mapstructure:"timeoutSeconds"`
	RequestLogLimit int    `mapstructure:"requestLogLimit"`
}

type VisionConnectionConfig struct {
	Provider                  string `mapstructure:"provider"`
	Model                     string `mapstructure:"model"`
	Prompt                    string `mapstructure:"prompt"`
	BaseURL                   string `mapstructure:"baseURL"`
	APIKey                    string `mapstructure:"apiKey"`
	TimeoutSeconds            int    `mapstructure:"timeoutSeconds"`
	UseDocOrientationClassify bool   `mapstructure:"useDocOrientationClassify"`
	UseDocUnwarping           bool   `mapstructure:"useDocUnwarping"`
	UseChartRecognition       bool   `mapstructure:"useChartRecognition"`
}

type PasskeyConfig struct {
	RPID    string   `mapstructure:"rpID"`
	RPName  string   `mapstructure:"rpName"`
	Origins []string `mapstructure:"origins"`
	AppID   string   `mapstructure:"appID"`
}

type LotteryConfig struct {
	Code            string                      `mapstructure:"code"`
	Name            string                      `mapstructure:"name"`
	Enabled         bool                        `mapstructure:"enabled"`
	RemoteLotteryID string                      `mapstructure:"remoteLotteryId"`
	RedCount        int                         `mapstructure:"redCount"`
	BlueCount       int                         `mapstructure:"blueCount"`
	RedMin          int                         `mapstructure:"redMin"`
	RedMax          int                         `mapstructure:"redMax"`
	BlueMin         int                         `mapstructure:"blueMin"`
	BlueMax         int                         `mapstructure:"blueMax"`
	DrawSchedule    LotteryDrawScheduleConfig   `mapstructure:"drawSchedule"`
	Recommendation  LotteryRecommendationConfig `mapstructure:"recommendation"`
	Sync            LotterySyncRuleConfig       `mapstructure:"sync"`

	OfficialVerification *OfficialVerificationConfig `mapstructure:"officialVerification"`
}

type OfficialVerificationConfig struct {
	Enabled bool   `mapstructure:"enabled"`
	Cron    string `mapstructure:"cron"`
}

type LotteryDrawScheduleConfig struct {
	Weekdays    []int  `mapstructure:"weekdays"`
	Time        string `mapstructure:"time"`
	AnchorIssue string `mapstructure:"anchorIssue"`
	AnchorDate  string `mapstructure:"anchorDate"`
}

type LotteryRecommendationConfig struct {
	Enabled       bool   `mapstructure:"enabled"`
	Cron          string `mapstructure:"cron"`
	Provider      string `mapstructure:"provider"`
	Count         int    `mapstructure:"count"`
	HistoryWindow int    `mapstructure:"historyWindow"`
	Model         string `mapstructure:"model"`
	Prompt        string `mapstructure:"prompt"`
	PromptVersion string `mapstructure:"promptVersion"`
}

type LotterySyncRuleConfig struct {
	Enabled     bool   `mapstructure:"enabled"`
	Cron        string `mapstructure:"cron"`
	HistorySize int    `mapstructure:"historySize"`
}

var Current Config
var IsProduction bool

func Init() error {
	settings := viper.New()
	settings.SetConfigFile("config/config.yaml")
	if err := settings.ReadInConfig(); err != nil {
		return err
	}

	var merged Config
	if _, err := os.Stat("config/config.local.yaml"); err == nil {
		var defaults Config
		if err := settings.Unmarshal(&defaults); err != nil {
			return err
		}
		settings.SetConfigFile("config/config.local.yaml")
		if err := settings.MergeInConfig(); err != nil {
			return err
		}

		// 本地列表会整体替换默认列表。按彩种预填默认值，再解码局部配置，保留显式 false。
		var overrides Config
		if err := settings.Unmarshal(&overrides); err != nil {
			return err
		}
		byCode := make(map[string]LotteryConfig, len(defaults.Lotteries))
		for _, rule := range defaults.Lotteries {
			byCode[rule.Code] = rule
		}
		for _, rule := range overrides.Lotteries {
			base := byCode[rule.Code]
			// 旧配置未设置独立的官方计划时，仍沿用极速同步开关。
			if rule.OfficialVerification == nil {
				base.OfficialVerification = nil
			}
			merged.Lotteries = append(merged.Lotteries, base)
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	if err := settings.Unmarshal(&merged); err != nil {
		return err
	}
	Current = merged
	IsProduction = Current.App.Env == "production"
	return nil
}
