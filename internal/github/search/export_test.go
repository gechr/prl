package search

// Exposed for black-box tests.
var (
	BuildExcludedOwnerQualifiers = buildExcludedOwnerQualifiers
	BuildFilterQualifiers        = buildFilterQualifiers
	BuildORQualifier             = buildORQualifier
	BuildOwnerQualifier          = buildOwnerQualifier
	CompactAuthorSearch          = compactAuthorSearch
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
	GraphQLPageInfo     = graphQLPageInfo
	GraphQLSearchPRNode = graphQLSearchPRNode
	ListCheckSuite      = listCheckSuite
	ListCheckSuites     = listCheckSuites
	ListResultCacheFile = listResultCacheFile
	SearchWindow        = searchWindow
)

const (
	CompactAuthorPage = compactAuthorPage
	PRFieldsFragment  = prFieldsFragment
)
