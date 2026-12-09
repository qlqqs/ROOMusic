package analysis

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"

	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
)

type SonicAnalyzer struct{ ffmpeg, embed string }

// OpenSonic 用一秒合成正弦验证解码、推理及输出格式。
func (a *Analyzer) OpenSonic(ctx context.Context, embedPath string) (*SonicAnalyzer, error) {
	runner := &SonicAnalyzer{ffmpeg: a.path, embed: embedPath}
	ctx, cancel := context.WithTimeout(ctx, selfTestTimeout)
	defer cancel()
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=1"}
	if _, err := runner.run(ctx, args, nil, nil); err != nil {
		return nil, err
	}
	return runner, nil
}

func (s *SonicAnalyzer) Analyze(ctx context.Context, file *os.File, cueIndex, cueEnd *int32) ([]byte, error) {
	return s.analyze(ctx, file, nil, nil, cueIndex, cueEnd)
}

func (s *SonicAnalyzer) AnalyzePCM(ctx context.Context, stdin io.Reader, input PCMInput) ([]byte, error) {
	return s.analyze(ctx, nil, stdin, &input, nil, nil)
}

func (s *SonicAnalyzer) analyze(ctx context.Context, file *os.File, stdin io.Reader, format *PCMInput, start, end *int32) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, trackTimeout)
	defer cancel()
	args, err := analysisInputArgs(stdin, format, start, end)
	if err != nil {
		analysisInputCloser(ctx, stdin)()
		return nil, err
	}
	return s.run(ctx, args, file, stdin)
}

func (s *SonicAnalyzer) run(ctx context.Context, args []string, file *os.File, stdin io.Reader) ([]byte, error) {
	encoded, err := s.pipeline(ctx, args, file, stdin)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, &Failure{Category: "timeout", Err: ctx.Err()}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return encoded, err
}

func (s *SonicAnalyzer) pipeline(ctx context.Context, args []string, file *os.File, stdin io.Reader) ([]byte, error) {
	closeInput := analysisInputCloser(ctx, stdin)
	defer closeInput()
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, &Failure{Category: "ffmpeg_exit", Err: err}
	}

	args = append(args, "-map", "0:a:0", "-ac", "1", "-ar", "16000", "-f", "f32le", "pipe:1")
	decode := analysisCommand(ctx, s.ffmpeg, args, file, stdin)
	decodeLog := newTailBuffer(stderrLimit)
	decode.Stdout, decode.Stderr = writer, decodeLog
	embed := analysisCommand(ctx, s.embed, nil, nil, reader)
	const outputSize = sonic.EmbeddingDim * 4
	output, embedLog := newTailBuffer(outputSize+1), newTailBuffer(stderrLimit)
	embed.Stdout, embed.Stderr = output, embedLog

	embedErr := startAnalysisProcess(embed)
	reader.Close()
	if embedErr != nil {
		writer.Close()
		return nil, &Failure{Category: "embed_exit", Err: embedErr}
	}
	decodeErr := startAnalysisProcess(decode)
	writer.Close()
	if decodeErr != nil {
		_ = embed.Cancel()
		_ = embed.Wait()
		return nil, &Failure{Category: "ffmpeg_exit", Err: decodeErr}
	}
	embedErr = embed.Wait()
	if embedErr != nil {
		// 推理提前退出时停止上游解码，包括可能仍在读取的 DSD 流。
		_ = decode.Cancel()
	}
	closeInput()
	decodeErr = decode.Wait()
	if embedErr != nil {
		return nil, &Failure{Category: "embed_exit", Err: fmt.Errorf("%w: %s", embedErr, embedLog.String())}
	}
	if decodeErr != nil {
		return nil, &Failure{Category: "ffmpeg_exit", Err: fmt.Errorf("%w: %s", decodeErr, decodeLog.String())}
	}
	if len(output.data) != outputSize {
		return nil, &Failure{Category: "embed_output", Err: errors.New("invalid embedding length")}
	}
	var vector sonic.Embedding
	for i := range vector {
		vector[i] = math.Float32frombits(binary.LittleEndian.Uint32(output.data[4*i:]))
	}
	encoded, err := sonic.EncodeEmbedding(vector)
	if err != nil {
		return nil, &Failure{Category: "embed_output", Err: err}
	}
	return encoded, nil
}
