package protocol

// DiagnosisSchemaVersion is the version of the structured failure diagnosis
// attached to a response. It is deliberately independent from the request/
// response envelope version: diagnosis is an optional, additive field.
const DiagnosisSchemaVersion = 1

const (
	DiagnosisConfidenceConfirmed = "confirmed"
	DiagnosisConfidenceLikely    = "likely"
	DiagnosisConfidenceUnknown   = "unknown"
)

const (
	DiagnosisCategoryInput        = "input"
	DiagnosisCategoryTarget       = "target"
	DiagnosisCategoryEnvironment  = "environment"
	DiagnosisCategoryPermission   = "permission"
	DiagnosisCategoryState        = "state"
	DiagnosisCategoryHost         = "host"
	DiagnosisCategoryTool         = "tool"
	DiagnosisCategoryVerification = "verification"
	DiagnosisCategoryUnknown      = "unknown"
)

const (
	DiagnosisActionRead   = "read"
	DiagnosisActionVerify = "verify"
	DiagnosisActionWait   = "wait"
	DiagnosisActionRetry  = "retry"
)

const (
	DiagnosisInterventionNone        = "none"
	DiagnosisInterventionConditional = "conditional"
	DiagnosisInterventionRequired    = "required"
)

const (
	DiagnosisOwnerUser       = "user"
	DiagnosisOwnerMaintainer = "maintainer"
)

// Diagnosis explains a failed command without replacing its raw error.
// Cause is the most likely explanation with its evidence and limits; NextActions
// are ordered and must not include a blind write retry; HumanIntervention marks
// when automation must stop and hand the decision or environment back to a
// person. It is descriptive only and never grants write permission.
type Diagnosis struct {
	SchemaVersion     int               `json:"schemaVersion"`
	RuleID            string            `json:"ruleId"`
	Category          string            `json:"category"`
	Cause             DiagnosisCause    `json:"cause"`
	NextActions       []NextAction      `json:"nextActions"`
	Avoid             []string          `json:"avoid,omitempty"`
	HumanIntervention HumanIntervention `json:"humanIntervention"`
}

type DiagnosisCause struct {
	Summary    string              `json:"summary"`
	Confidence string              `json:"confidence"`
	Evidence   []DiagnosisEvidence `json:"evidence"`
	Limits     string              `json:"limits,omitempty"`
}

type DiagnosisEvidence struct {
	Source string `json:"source"`
	Text   string `json:"text"`
}

type NextAction struct {
	Kind        string `json:"kind"`
	Instruction string `json:"instruction"`
	Command     string `json:"command,omitempty"`
	When        string `json:"when,omitempty"`
}

type HumanIntervention struct {
	Need    string `json:"need"`
	Trigger string `json:"trigger,omitempty"`
	Owner   string `json:"owner,omitempty"`
	Action  string `json:"action,omitempty"`
	Resume  string `json:"resume,omitempty"`
}
