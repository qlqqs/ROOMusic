package tool

import (
	"bytes"
	"encoding/json"
	"slices"
)

// Outcome 是方案项的展示快照。指针区分空字段与不适用的值。
type Outcome struct {
	Kind string `json:"kind"`
	OutcomeValues
	OutcomeStep
}

type OutcomeValues struct {
	Field   string  `json:"field,omitempty"`
	Current *string `json:"current,omitempty"`
	Other   *string `json:"other,omitempty"`
	Next    *string `json:"next,omitempty"`
	Source  string  `json:"source,omitempty"`
}

type OutcomeStep struct {
	Step string `json:"step,omitempty"`
	Then string `json:"then,omitempty"`
}

const stepChoice = `{"additionalProperties":false,"required":["kind","step"],"properties":{"kind":{"enum":["step"]},"step":{"type":"string","minLength":1,"maxLength":80},"then":{"type":"string","maxLength":80}}}`
const sourceChoice = `,"source":{"type":"string","minLength":1,"maxLength":40,"description":"选择该字段的有效外部来源"}`
const keepChoice = `{"additionalProperties":false,"required":["kind"],"properties":{"kind":{"enum":["keep"]}` + sourceChoice + `}}`
const adoptChoice = `{"additionalProperties":false,"required":["kind"],"properties":{"kind":{"enum":["adopt"]}` + sourceChoice + `}}`
const setChoice = `{"additionalProperties":false,"required":["kind"],"properties":{"kind":{"enum":["set"]}}}`
const outcomeStart = `{"type":"object","description":"字段名和完整值由后端预览填写。需要用户先操作时用 step 写步骤，可附 then。","anyOf":[` + stepChoice
const stepOutcomeSchema = outcomeStart + `]}`
const KeepOutcomeSchema = outcomeStart + `,` + keepChoice + `]}`
const SetOutcomeSchema = outcomeStart + `,` + setChoice + `]}`
const EditOutcomeSchema = outcomeStart + `,` + setChoice + `,` + adoptChoice + `]}`

// 各业务包声明展示依据，注册时给相同合同补上展示改法。令牌和后台必填的证据另有用途。
func (d *Definition) compileInput() (*schema, error) {
	input, err := compileSchema(d.Input)
	if err != nil || d.Scope != ScopeShared {
		return input, err
	}
	if input.properties["outcome"] != nil {
		return input, nil
	}
	basis := input.properties["basis"]
	if basis == nil || basis.typ != "object" || basis.properties["source"] == nil || basis.properties["note"] == nil || slices.Contains(input.required, "basis") {
		return input, nil
	}
	var object map[string]any
	decoder := json.NewDecoder(bytes.NewReader(d.Input))
	decoder.UseNumber()
	if err := decoder.Decode(&object); err != nil {
		return nil, err
	}
	object["properties"].(map[string]any)["outcome"] = json.RawMessage(stepOutcomeSchema)
	d.Input, err = json.Marshal(object)
	if err != nil {
		return nil, err
	}
	input.properties["outcome"], err = compileSchema(json.RawMessage(stepOutcomeSchema))
	return input, err
}
