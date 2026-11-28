package apicontract

const (
	ModelProtocolOpenAI    = "openai"
	ModelProtocolResponses = "responses"
	ModelProtocolMessages  = "messages"

	NativeSearchSupported   = "supported"
	NativeSearchUnsupported = "unsupported"
	NativeSearchUnknown     = "unknown"

	ToolSupportSupported   = "supported"
	ToolSupportUnsupported = "unsupported"
	ToolSupportUnconfirmed = "unconfirmed"
)

func ModelProtocols() []string {
	return []string{ModelProtocolOpenAI, ModelProtocolResponses, ModelProtocolMessages}
}

func ReasoningEfforts() []string  { return []string{"low", "medium", "high"} }
func SearchSources() []string     { return []string{"none", "searxng", "tavily", "native"} }
func ConversationModes() []string { return []string{"assistant", "steward", "operator"} }

func NativeSearchOverrides() []string {
	return []string{NativeSearchSupported, NativeSearchUnsupported, NativeSearchUnknown}
}

func ToolSupportOverrides() []string {
	return []string{ToolSupportSupported, ToolSupportUnsupported, ToolSupportUnconfirmed}
}
