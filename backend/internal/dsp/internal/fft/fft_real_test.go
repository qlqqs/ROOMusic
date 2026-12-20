package fft

import (
	"fmt"
	"math"
	"math/cmplx"
	"math/rand/v2"
	"testing"
)

func TestRealTransformsMatchComplex(t *testing.T) {
	for _, n := range []int{1, 2, 8, 32} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			x := make([]float64, n)
			full := make([]complex128, n)
			for i := range x {
				x[i] = float64(i%7) - 2.25
				full[i] = complex(x[i], 0)
			}
			original := append([]float64(nil), x...)
			p := New(n)
			p.Forward(full)
			half := make([]complex128, n/2+1)
			p.RealForward(half, x)
			for k := range half {
				assertComplex(t, k, half[k], full[k])
			}
			spectrum := append([]complex128(nil), half...)
			got := make([]float64, n)
			p.RealInverse(got, half)
			p.Inverse(full)
			for i := range got {
				assertComplex(t, i, complex(got[i], 0), full[i])
				assertComplex(t, i, complex(got[i], 0), complex(float64(n)*original[i], 0))
				if x[i] != original[i] {
					t.Fatalf("RealForward 修改了输入样本 %d", i)
				}
			}
			for k := range half {
				if half[k] != spectrum[k] {
					t.Fatalf("RealInverse 修改了频谱 %d", k)
				}
			}
		})
	}
}

func assertComplex(t *testing.T, index int, got, want complex128) {
	t.Helper()
	err := cmplx.Abs(got - want)
	if math.IsNaN(err) || err > 1e-12 {
		t.Fatalf("索引 %d = %v, want %v（误差 %g）", index, got, want, err)
	}
}

// 计划自带的工作缓冲跨调用复用：连续多次变换的结果与每次新建计划逐位相同，且不再逐次分配。
func TestRealTransformsReuseThePlanBuffer(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for _, n := range []int{2, 8, 64, 4096} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			reused := New(n)
			for round := range 4 {
				x := make([]float64, n)
				for i := range x {
					x[i] = rng.Float64()*2 - 1
				}
				got, want := make([]complex128, n/2+1), make([]complex128, n/2+1)
				reused.RealForward(got, x)
				New(n).RealForward(want, x)
				back, wantBack := make([]float64, n), make([]float64, n)
				reused.RealInverse(back, got)
				New(n).RealInverse(wantBack, want)
				for k := range got {
					if math.Float64bits(real(got[k])) != math.Float64bits(real(want[k])) || math.Float64bits(imag(got[k])) != math.Float64bits(imag(want[k])) {
						t.Fatalf("第 %d 轮频点 %d = %v，新计划为 %v", round, k, got[k], want[k])
					}
				}
				for i := range back {
					if math.Float64bits(back[i]) != math.Float64bits(wantBack[i]) {
						t.Fatalf("第 %d 轮样本 %d = %v，新计划为 %v", round, i, back[i], wantBack[i])
					}
				}
			}
			x, spectrum, out := make([]float64, n), make([]complex128, n/2+1), make([]float64, n)
			if allocs := testing.AllocsPerRun(10, func() { reused.RealForward(spectrum, x) }); allocs != 0 {
				t.Fatalf("RealForward 每次分配 %v 次", allocs)
			}
			if allocs := testing.AllocsPerRun(10, func() { reused.RealInverse(out, spectrum) }); allocs != 0 {
				t.Fatalf("RealInverse 每次分配 %v 次", allocs)
			}
		})
	}
}

// 只做复数变换的计划不占实数变换缓冲；任一实数变换首次调用时才分配 N/2 点。
func TestComplexOnlyPlansDoNotAllocateTheRealBuffer(t *testing.T) {
	const n = 1 << 12
	if allocs := testing.AllocsPerRun(10, func() { New(n) }); allocs != 2 {
		t.Fatalf("New 分配 %v 次，期望只有计划与旋转因子表 2 次", allocs)
	}
	p := New(n)
	x := make([]complex128, n)
	p.Forward(x)
	p.Inverse(x)
	if p.work != nil {
		t.Fatalf("复数变换后分配了 %d 点实数缓冲", len(p.work))
	}
	for name, run := range map[string]func(*Plan){
		"RealForward": func(p *Plan) { p.RealForward(make([]complex128, n/2+1), make([]float64, n)) },
		"RealInverse": func(p *Plan) { p.RealInverse(make([]float64, n), make([]complex128, n/2+1)) },
	} {
		p := New(n)
		run(p)
		if len(p.work) != n/2 {
			t.Fatalf("首次 %s 后缓冲为 %d 点，期望 %d", name, len(p.work), n/2)
		}
	}
}
