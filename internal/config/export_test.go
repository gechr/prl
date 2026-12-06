package config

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

const (
	KeyTUISortKey   = keyTUISortKey
	KeyTUISortOrder = keyTUISortOrder
)
