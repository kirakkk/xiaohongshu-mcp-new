package main

import (
	"flag"
	"os"
	"strconv"

	"github.com/sirupsen/logrus"
	"github.com/xpzouying/xiaohongshu-mcp/configs"
)

func main() {
	var (
		headless           bool
		binPath            string // 浏览器二进制文件路径
		port               string
		browserConcurrency int
	)
	flag.BoolVar(&headless, "headless", true, "是否无头模式")
	flag.StringVar(&binPath, "bin", "", "浏览器二进制文件路径")
	flag.StringVar(&port, "port", ":18060", "端口")
	flag.IntVar(&browserConcurrency, "browser-concurrency", 0, "浏览器任务并发数；默认读取 XHS_BROWSER_CONCURRENCY，未设置时为 1")
	flag.Parse()

	runtimeLogStore := InitRuntimeLogging()

	if len(binPath) == 0 {
		binPath = os.Getenv("ROD_BROWSER_BIN")
	}

	if browserConcurrency <= 0 {
		browserConcurrency = 1
		if raw := os.Getenv("XHS_BROWSER_CONCURRENCY"); raw != "" {
			parsed, err := strconv.Atoi(raw)
			if err != nil || parsed < 1 {
				logrus.Warnf("invalid XHS_BROWSER_CONCURRENCY=%q, fallback to 1", raw)
			} else {
				browserConcurrency = parsed
			}
		}
	}

	configs.InitHeadless(headless)
	configs.SetBinPath(binPath)
	configs.SetBrowserTaskConcurrency(browserConcurrency)
	logrus.Infof("browser task concurrency=%d", configs.GetBrowserTaskConcurrency())

	// 初始化服务
	xiaohongshuService := NewXiaohongshuService()

	// 创建并启动应用服务器
	appServer, err := NewAppServer(xiaohongshuService, runtimeLogStore)
	if err != nil {
		logrus.Fatalf("failed to create app server: %v", err)
	}
	if err := appServer.Start(port); err != nil {
		logrus.Fatalf("failed to run server: %v", err)
	}
}
