package vars

// TestFeatures are the experiments on the robot page's Test features tab. All are off by default and count
// for every robot on this wire-pod.
type TestFeatures struct {
	Tasks struct {
		Enable    bool              `json:"enable"`
		URL       string            `json:"url"`
		Token     string            `json:"token"`
		Targets   map[string]string `json:"targets"` // robot serial -> list or calendar name at the task service
		Reminders bool              `json:"reminders"`
	} `json:"tasks"`
	Guesser struct {
		Enable        bool    `json:"enable"`
		URL           string  `json:"url"`
		MinConfidence float64 `json:"min_confidence"` // 0 = the default
	} `json:"guesser"`
	FollowUp bool `json:"follow_up"`
	Voice    struct {
		Enable      bool   `json:"enable"`
		URL         string `json:"url"`
		Token       string `json:"token"`
		Model       string `json:"model"`
		FixedModels string `json:"fixed_models"`
		Fallback    bool   `json:"fallback"`
	} `json:"voice"`
	Motion bool `json:"motion"`
}
