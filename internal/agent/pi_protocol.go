package agent

import "encoding/json"

// decodePiState tolerates missing fields in older RPC implementations.
func decodePiState(raw json.RawMessage) (PiSessionState, error) {
	var wire struct {
		Model               struct{ ID, Name, Provider string } `json:"model"`
		ThinkingLevel       string                              `json:"thinkingLevel"`
		IsStreaming         bool                                `json:"isStreaming"`
		IsCompacting        bool                                `json:"isCompacting"`
		AutoCompaction      bool                                `json:"autoCompactionEnabled"`
		SteeringMode        string                              `json:"steeringMode"`
		FollowUpMode        string                              `json:"followUpMode"`
		SessionID           string                              `json:"sessionId"`
		SessionName         string                              `json:"sessionName"`
		MessageCount        int                                 `json:"messageCount"`
		PendingMessageCount int                                 `json:"pendingMessageCount"`
	}
	err := json.Unmarshal(raw, &wire)
	return PiSessionState{ModelID: wire.Model.ID, ModelName: wire.Model.Name, Provider: wire.Model.Provider, ThinkingLevel: wire.ThinkingLevel, IsStreaming: wire.IsStreaming, IsCompacting: wire.IsCompacting, AutoCompaction: wire.AutoCompaction, SteeringMode: wire.SteeringMode, FollowUpMode: wire.FollowUpMode, SessionID: wire.SessionID, SessionName: wire.SessionName, MessageCount: wire.MessageCount, PendingMessageCount: wire.PendingMessageCount}, err
}
