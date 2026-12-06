package core

import "fmt"

const Version = "0.1.0"

// Action represents a single executable action (bash command) parsed from a model response.
type Action struct {
	Command    string `json:"command"`
	ToolCallID string `json:"tool_call_id,omitempty"`
}

// ExecOutput represents the result of executing an Action in an Environment.
type ExecOutput struct {
	Output        string         `json:"output"`
	ReturnCode    int            `json:"return_code"`
	ExceptionInfo string         `json:"exception_info"`
	Extra         map[string]any `json:"extra,omitempty"`
}

// ToolFunction describes a function call inside an OpenAI-style ToolCall.
type ToolFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// ToolCall represents an OpenAI-compatible assistant tool call.
type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function ToolFunction `json:"function"`
}

// Message is the unified conversation and trahectory message structure.
type Message struct {
	Role       string         `json:"role"`
	Content    string         `json:"content"`
	ToolCalls  []ToolCall     `json:"tool_calls,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
	Extra      map[string]any `json:"extra,omitempty"`
}

// Model defines the contract for language model backends.
type Model interface {
	Query(messages []Message) (Message, error)
	FormatMessage(role string, contenct string, extra map[string]any) Message
	FormatObservationMessages(message Message, outputs []ExecOutput, templateVars map[string]any) ([]Message, error)
	GetTemplateVars() map[string]any
	Serialize() map[string]any
}

// Environment defines the contract for command execution environments.
type Environment interface {
	Execute(action Action, cwd string) (ExecOutput, error)
	GetTemplateVars() map[string]any
	Serialize() map[string]any
	Close() error
}

// Agent defines the contract for an autonomous or interactive agent.
type Agent interface {
	Run(task string, extraVars map[string]any) (map[string]any, error)
	Save(path string, extraDicts ...map[string]any) (map[string]any, error)
}

// FlowInterrupter - InterruptAgentFlow exception hierarchy.
type FlowInterrupter interface {
	error
	FlowMessages() []Message
}

type InterruptFlowError struct {
	Kind     string
	Messages []Message
}

func (e *InterruptFlowError) Error() string {
	return fmt.Sprintf("agent flow interrupted (%s)", e.Kind)
}

func (e *InterruptFlowError) FlowMessages() []Message {
	return e.Messages
}

// SubmittedError indicates the agent issued COMPLETE_TASK_AND_SUBMIT_FINAL_OUTPUT.
type SubmittedError struct{ InterruptFlowError }

// LimitsExceededError indicates step or cost limits were reached.
type LimitsExceededError struct{ InterruptFlowError }

// TimeExceededError indicates the wall-clock time limit was reached.
type TimeExceededError struct{ InterruptFlowError }

// UserInterruptionError indicates the user interrupted or rejected an action.
type UserInterruptionError struct{ InterruptFlowError }

// FormatError indicates the model output did not match the expected tool/action format.
type FormatError struct{ InterruptFlowError }

func NewSubmittedError(msgs ...Message) *SubmittedError {
	return &SubmittedError{InterruptFlowError{Kind: "Submitted", Messages: msgs}}
}
func NewLimitsExceededError(msgs ...Message) *LimitsExceededError {
	return &LimitsExceededError{InterruptFlowError{Kind: "LimitsExceeded", Messages: msgs}}
}
func NewTimeExceededError(msgs ...Message) *TimeExceededError {
	return &TimeExceededError{InterruptFlowError{Kind: "TimeExceeded", Messages: msgs}}
}
func NewUserInterruptionError(msgs ...Message) *UserInterruptionError {
	return &UserInterruptionError{InterruptFlowError{Kind: "UserInterruption", Messages: msgs}}
}
func NewFormatError(msgs ...Message) *FormatError {
	return &FormatError{InterruptFlowError{Kind: "FormatError", Messages: msgs}}
}
