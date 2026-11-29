package tool

import (
	"bytes"
	"encoding/json"
	"slices"
)

// 各种改法只接收确认卡能展示的字段。现值、改后值可为空字符串，表示该字段为空。
const outcomeField = `"field":{"type":"string","maxLength":20}`
const outcomeCurrent = `"current":{"type":"string","maxLength":300}`
const outcomeNext = `"next":{"type":"string","maxLength":300}`
const outcomeSource = `"source":{"type":"string","maxLength":40}`

const outcomeSchema = `{
	"type":"object",
	"description":"修改或核对元数据都填写改法。field 可填中文字段名。keep 保留 current，可用 other 和 source 写出未采用的外部值及来源。adopt 从 current 改用外部值 next，可附来源 source。set 从 current 改为管家给出的 next。step 用祈使句写用户须先做的 step，可用 then 写之后的操作。",
	"anyOf":[
		{"additionalProperties":false,"required":["kind","current"],"properties":{"kind":{"enum":["keep"]},` + outcomeField + `,` + outcomeCurrent + `,` + outcomeSource + `,"other":{"type":"string","maxLength":300}}},
		{"additionalProperties":false,"required":["kind","current","next"],"properties":{"kind":{"enum":["adopt"]},` + outcomeField + `,` + outcomeCurrent + `,` + outcomeNext + `,` + outcomeSource + `}},
		{"additionalProperties":false,"required":["kind","current","next"],"properties":{"kind":{"enum":["set"]},` + outcomeField + `,` + outcomeCurrent + `,` + outcomeNext + `}},
		{"additionalProperties":false,"required":["kind","step"],"properties":{"kind":{"enum":["step"]},` + outcomeField + `,"step":{"type":"string","minLength":1,"maxLength":80},"then":{"type":"string","maxLength":80}}}
	]
}`

// 各业务包声明展示依据，注册时给相同合同补上展示改法。令牌和后台必填的证据另有用途。
func (d *Definition) compileInput() (*schema, error) {
	input, err := compileSchema(d.Input)
	if err != nil || d.Scope != ScopeShared {
		return input, err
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
	object["properties"].(map[string]any)["outcome"] = json.RawMessage(outcomeSchema)
	d.Input, err = json.Marshal(object)
	if err != nil {
		return nil, err
	}
	input.properties["outcome"], err = compileSchema(json.RawMessage(outcomeSchema))
	return input, err
}
