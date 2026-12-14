package tray

type Callbacks struct {
	OnNotification func(string)
	OnShow         func()
	OnToggle       func()
	OnQuit         func()
}

type State struct {
	Unread        bool
	Tooltip       string
	ShowLabel     string
	StatusLine    string
	ToggleLabel   string
	ToggleEnabled bool
	QuitLabel     string
}
