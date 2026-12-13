package provider

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

func TestRequestTokenCalibration(t *testing.T) {
	raw, err := os.ReadFile("testdata/token_calibration.json")
	if err != nil {
		t.Fatal(err)
	}
	// 校准源只有七类字符汇总，混合长串另用原文验证。
	var rows []struct {
		Name                                            string
		Letters, Digits, Runs, Punct, Space, CJK, Other int64
		MaxTokens                                       int64 `json:"max_tokens"`
	}
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 302 {
		t.Fatalf("校准样本数 %d，期望 302", len(rows))
	}
	ratios := make([]float64, 0, len(rows))
	var totalEstimate, totalMax int64
	for _, row := range rows {
		if row.MaxTokens <= 0 {
			t.Fatalf("%s 缺少分词器实测最大值", row.Name)
		}
		counts := classes{letters: row.Letters, digits: row.Digits, runs: row.Runs, punct: row.Punct,
			space: row.Space, cjk: row.CJK, other: row.Other}
		estimated := counts.tokens()
		if row.Name == "first:admin-openai.json" && (estimated < 28000 || estimated > 38000) {
			t.Errorf("校准语料中的管理员首轮输入为 %d token，期望 28000–38000", estimated)
		}
		ratios = append(ratios, float64(estimated)/float64(row.MaxTokens))
		totalEstimate += estimated
		totalMax += row.MaxTokens
	}
	slices.Sort(ratios)
	p1, total := ratios[len(rows)/100], float64(totalEstimate)/float64(totalMax)
	t.Logf("p1 = %.6f，总量比 = %.6f", p1, total)
	if p1 < 1 || total > 1.25 {
		t.Errorf("校准要求 p1 ≥ 1.0、总量比 ≤ 1.25")
	}
}

func TestCountClasses(t *testing.T) {
	for _, tc := range []struct {
		text string
		want classes
	}{
		{"aBCDEFGHIJKLMNOP", classes{letters: 16, runs: 1}},
		{"aBCDEFGHIJKLMNOPQ", classes{mixed: 17, runs: 1}},
		{"abcdefghijklmnop1", classes{mixed: 17, runs: 1}},
		{"abcdefghijklmno1", classes{letters: 15, digits: 1, runs: 1}},
		{"12345678901234567", classes{digits: 17, runs: 1}},
		{"ABCDEFGHIJKLMNOPQ", classes{letters: 17, runs: 1}},
		{"Hi, 2\n中文かな한，!🙂end", classes{letters: 5, digits: 1, runs: 3, punct: 2, space: 2, cjk: 5, other: 2}},
	} {
		t.Run(tc.text, func(t *testing.T) {
			if got := countClasses(tc.text); got != tc.want {
				t.Errorf("字符计数 %+v，期望 %+v", got, tc.want)
			}
		})
	}
}
