package search

const (
	PRFieldsFragment = prFieldsFragment
)

// Exposed for black-box tests.
var (
	BuildExcludedOwnerQualifiers = buildExcludedOwnerQualifiers
	BuildFilterQualifiers        = buildFilterQualifiers
	BuildORQualifier             = buildORQualifier
	BuildOwnerQualifier          = buildOwnerQualifier
	ExecuteListSearch            = executeListSearch
	ExecuteSearchGraphQL         = executeSearchGraphQL
	GraphQLSearchQuery           = graphQLSearchQuery
	HydrateStackMetadata         = hydrateStackMetadata
	ListResultCachePath          = listResultCachePath
	LoadListResultCache          = loadListResultCache
	ParseDate                    = parseDate
	TestCheckSuite               = testCheckSuite
	ToPullRequestGraphQL         = toPullRequestGraphQL
)

type (
	CommitStatusRollup  = commitStatusRollup
	GraphQLSearchPRNode = graphQLSearchPRNode
	ListCheckSuite      = listCheckSuite
	ListCheckSuites     = listCheckSuites
	ListResultCacheFile = listResultCacheFile
)
