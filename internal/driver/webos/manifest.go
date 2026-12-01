package webos

var manifestPermissions = []string{
	"CONTROL_AUDIO",
	"CONTROL_POWER",
	"READ_APP_STATUS",
	"READ_INSTALLED_APPS",
	"READ_NETWORK_STATE",
	"READ_POWER_STATE",
	"READ_RUNNING_APPS",
	"READ_SETTINGS",
	"READ_TV_CURRENT_TIME",
	"READ_UPDATE_INFO",
}

func registerPayload(clientKey string) map[string]any {
	payload := map[string]any{
		"forcePairing": false,
		"pairingType":  "PROMPT",
		"manifest": map[string]any{
			"appVersion":      "1.1",
			"manifestVersion": 1,
			"permissions":     manifestPermissions,
		},
	}
	if clientKey != "" {
		payload["client-key"] = clientKey
	}
	return payload
}
