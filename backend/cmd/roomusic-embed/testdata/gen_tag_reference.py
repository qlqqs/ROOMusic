"""用 Essentia 和 ONNX Runtime 逐片生成 tag-reference.f32。"""
import json
import sys
from pathlib import Path

import essentia.standard as es
import numpy as np
import onnxruntime as ort


def main():
    model, heads = (Path(value) for value in sys.argv[1:])
    here = Path(__file__).resolve().parent
    signal = here.parents[2] / "internal/playback/sonic/testdata/signal.f32"
    pcm = np.tile(np.fromfile(signal, dtype="<f4"), 6)
    mel = es.TensorflowInputMusiCNN()
    cutter = es.FrameCutter(frameSize=512, hopSize=256)
    frames = []
    while (frame := cutter(pcm)).size:
        frames.append(mel(frame))
    frames = np.stack(frames)

    opts = ort.SessionOptions()
    opts.intra_op_num_threads = 1
    opts.inter_op_num_threads = 1

    def load(path):
        return ort.InferenceSession(path, opts, providers=["CPUExecutionProvider"])

    effnet = load(model)
    patches = [frames[i:i + 128][None, :] for i in range(0, len(frames) - 127, 62)]
    assert len(patches) == 35
    predictions = [effnet.run(["embeddings", "activations"], {"melspectrogram": p}) for p in patches]
    columns = [np.concatenate([genres for _, genres in predictions])]
    for name, positive in (
        ("mood_relaxed", "relaxed"), ("mood_happy", "happy"), ("mood_sad", "sad"),
        ("mood_aggressive", "aggressive"), ("mood_party", "party"), ("mood_acoustic", "acoustic"),
        ("mood_electronic", "electronic"), ("danceability", "danceable"),
        ("voice_instrumental", "instrumental"), ("mtg_jamendo_moodtheme", None),
        ("mtg_jamendo_instrument", None),
    ):
        path = heads / f"{name}-discogs-effnet-1.onnx"
        session = load(path)
        scores = np.concatenate([
            session.run(["activations"], {"embeddings": embedding})[0] for embedding, _ in predictions
        ])
        if positive is not None:
            classes = json.loads(path.with_suffix(".json").read_text())["classes"]
            index = classes.index(positive)
            scores = scores[:, index:index+1]
        columns.append(scores)
    scores = np.concatenate(columns, axis=1)
    assert scores.shape == (35, 505)
    print(f"{len(pcm)} samples, {len(frames)} frames, {scores.shape[0]} patches, {scores.shape[1]} scores per patch")
    scores.mean(axis=0, dtype=np.float64).astype("<f4").tofile(here / "tag-reference.f32")


if __name__ == "__main__":
    main()
