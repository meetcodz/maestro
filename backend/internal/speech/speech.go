// Package speech will provide STT, VAD, and TTS adapters in Milestone 4.
package speech

// ServiceStatus describes readiness of local speech runtimes.
type ServiceStatus struct {
	STTReady bool `json:"stt_ready"`
	VADReady bool `json:"vad_ready"`
	TTSReady bool `json:"tts_ready"`
}
