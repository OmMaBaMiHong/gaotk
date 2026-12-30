package websearch

// SearchResult represents a single web search result.
type SearchResult struct {
	URL     string `json:"url"`
	Title   string `json:"title"`
	Snippet string `json:"snippet"`
	PageAge string `json:"page_age,omitempty"`
}

// SearchRequest describes a web search to perform.
type SearchRequest struct {
	Query             string
	MaxResults        int    // defaults to defaultMaxResults if <= 0
	ProxyURL          string // optional HTTP proxy URL
	PreferredProvider string // optional preferred vendor (e.g. "bocha", "tavily"); falls over automatically on failure
}

// SearchResponse holds the results of a web search.
type SearchResponse struct {
	Results []SearchResult
	Query   string // the query that was actually executed
}

const defaultMaxResults = 5

// Provider type identifiers.
const (
	ProviderTypeDeepSeek   = "deepseek"
	ProviderTypeGoogle     = "google"
	ProviderTypeSerper     = "serper"
	ProviderTypeBocha      = "bocha"
	ProviderTypeTavily     = "tavily"
	ProviderTypeExa        = "exa"
	ProviderTypeBrave      = "brave"
	ProviderTypeSearchAPI  = "searchapi"
	ProviderTypeDuckDuckGo = "duckduckgo"
)

// ProviderRequiresAPIKey reports whether the given provider type requires a non-empty API key.
func ProviderRequiresAPIKey(providerType string) bool {
	switch providerType {
	case ProviderTypeDuckDuckGo:
		return false
	default:
		return true
	}
}

// DefaultBaseURL returns the canonical default base URL for a given provider type.
func DefaultBaseURL(providerType string) string {
	switch providerType {
	case ProviderTypeDeepSeek:
		return "https://api.deepseek.com"
	case ProviderTypeGoogle:
		return "https://generativelanguage.googleapis.com"
	case ProviderTypeSerper:
		return "https://google.serper.dev"
	case ProviderTypeBocha:
		return "https://api.bochaai.com"
	case ProviderTypeTavily:
		return "https://api.tavily.com"
	case ProviderTypeExa:
		return "https://api.exa.ai"
	case ProviderTypeBrave:
		return "https://api.search.brave.com"
	case ProviderTypeSearchAPI:
		return "https://www.searchapi.io"
	case ProviderTypeDuckDuckGo:
		return "https://www.bing.com"
	default:
		return ""
	}
}
