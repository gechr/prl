package config

const (
	KeyTUISortKey   = keyTUISortKey
	KeyTUISortOrder = keyTUISortOrder
)

// Exposed for black-box tests.
var (
	ConfiguredPresets    = configuredPresets
	DefaultPresets       = defaultPresets
	ParsePresetCondition = parsePresetCondition
	SaveConfigKey        = saveConfigKey
	StatePath            = statePath
	ValidatePresets      = validatePresets
	ValidateTimePresets  = validateTimePresets
)
