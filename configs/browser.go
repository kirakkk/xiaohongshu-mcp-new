package configs

var (
	useHeadless = true

	binPath = ""

	browserTaskConcurrency = 1
)

func InitHeadless(h bool) {
	useHeadless = h
}

// IsHeadless 是否无头模式。
func IsHeadless() bool {
	return useHeadless
}

func SetBinPath(b string) {
	binPath = b
}

func GetBinPath() string {
	return binPath
}

func SetBrowserTaskConcurrency(n int) {
	if n < 1 {
		n = 1
	}
	browserTaskConcurrency = n
}

func GetBrowserTaskConcurrency() int {
	if browserTaskConcurrency < 1 {
		return 1
	}
	return browserTaskConcurrency
}
