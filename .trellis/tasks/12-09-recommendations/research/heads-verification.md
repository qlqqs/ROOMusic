# 分类头验证

使用 ONNX Runtime 1.32.0 CPU，以三个合成梅尔片作为一个批次。EffNet 单次 Run 同时取得 embeddings（3×1280）和 activations（3×400），后者与元数据的 400 个流派类名逐项对应。

EffNet ONNX SHA-256 为 `a280825b334797cf677939db8cd5762c0392aedd0ca6415dbc1cd083f045e43c`。输入 melspectrogram ['batch_size', 128, 96]；输出 activations ['batch_size', 400]，embeddings ['batch_size', 1280]。

## mood_relaxed

- 输入 `embeddings ['unk__6', 1280]`。
- 输出 `activations ['unk__7', 2]`。用 `activations` 取概率。
- 批量 3×1280 与逐片推理分数一致（绝对容差 1e-6，相对容差 1e-5）。
- 类别顺序为 non_relaxed, relaxed。
- ONNX SHA-256 为 `8ba6515a1e5943a72b3b475e3a25fc7a2ff04142c3eaa6aa0716fca371efdfff`，JSON SHA-256 为 `86c0fe1c2c6d49bf08537bc2d3a602204feaede011ed119c1fc6c36270f60e6a`。
- 正类 relaxed 的下标为 1（从 0 开始）。

## mood_happy

- 输入 `embeddings ['unk__6', 1280]`。
- 输出 `activations ['unk__7', 2]`。用 `activations` 取概率。
- 批量 3×1280 与逐片推理分数一致（绝对容差 1e-6，相对容差 1e-5）。
- 类别顺序为 happy, non_happy。
- ONNX SHA-256 为 `0ca322819ef137b4b87e9866bffe7370a630e6f1165184ec106326cef6f81e06`，JSON SHA-256 为 `ed4601bc396b23367d29cf45aa327366cdfdbd3e2baeb7a3f7893237f1ffd9e6`。
- 正类 happy 的下标为 0（从 0 开始）。

## mood_sad

- 输入 `embeddings ['unk__6', 1280]`。
- 输出 `activations ['unk__7', 2]`。用 `activations` 取概率。
- 批量 3×1280 与逐片推理分数一致（绝对容差 1e-6，相对容差 1e-5）。
- 类别顺序为 non_sad, sad。
- ONNX SHA-256 为 `1a50d11c23181bdfdeabc7d6032a2dad829dfc19c3776d2ee57ef1724cb08805`，JSON SHA-256 为 `7f2c00099ad8255af33e43ab77d1ac2c86a1dd9f46d3e5ea2a9a52246f5033d9`。
- 正类 sad 的下标为 1（从 0 开始）。

## mood_aggressive

- 输入 `embeddings ['unk__6', 1280]`。
- 输出 `activations ['unk__7', 2]`。用 `activations` 取概率。
- 批量 3×1280 与逐片推理分数一致（绝对容差 1e-6，相对容差 1e-5）。
- 类别顺序为 aggressive, not_aggressive。
- ONNX SHA-256 为 `de36550b5d1660791ad732ed6de6ebfdc3e65dcf50b928b2578ddf103dbfb400`，JSON SHA-256 为 `81773e95d78db1b93283d73b2d06344d1ff79685b57d9428a40d47fdfcf537b8`。
- 正类 aggressive 的下标为 0（从 0 开始）。

## mood_party

- 输入 `embeddings ['unk__6', 1280]`。
- 输出 `activations ['unk__7', 2]`。用 `activations` 取概率。
- 批量 3×1280 与逐片推理分数一致（绝对容差 1e-6，相对容差 1e-5）。
- 类别顺序为 non_party, party。
- ONNX SHA-256 为 `c50ac2106ec2f209dd04ad48756582df0e3f3512235310d1a4a3fcc453745f04`，JSON SHA-256 为 `a7f15c6e05db7c3e9226646a87162ebb9cc00aea8bdbbc910aedafa7f4a8fdfb`。
- 正类 party 的下标为 1（从 0 开始）。

## mood_acoustic

- 输入 `embeddings ['unk__6', 1280]`。
- 输出 `activations ['unk__7', 2]`。用 `activations` 取概率。
- 批量 3×1280 与逐片推理分数一致（绝对容差 1e-6，相对容差 1e-5）。
- 类别顺序为 acoustic, non_acoustic。
- ONNX SHA-256 为 `56b02abf772b9c1cf528e4d6521d6e09515cedccce47895ee5de8de33fbdf848`，JSON SHA-256 为 `45f61055d1d87d5e7f8a413b06b57eca20c3af1a23cf8912e0d916422e5207e1`。
- 正类 acoustic 的下标为 0（从 0 开始）。

## mood_electronic

- 输入 `embeddings ['unk__6', 1280]`。
- 输出 `activations ['unk__7', 2]`。用 `activations` 取概率。
- 批量 3×1280 与逐片推理分数一致（绝对容差 1e-6，相对容差 1e-5）。
- 类别顺序为 electronic, non_electronic。
- ONNX SHA-256 为 `4cc09140d5b078cf39e55975a23cba813e6bd4014092b78e8c415fa32a382149`，JSON SHA-256 为 `150c21220b7f383868b60e495163498dbabfc4f73d4d1804f525ef352f2897b9`。
- 正类 electronic 的下标为 0（从 0 开始）。

## danceability

- 输入 `embeddings ['unk__6', 1280]`。
- 输出 `activations ['unk__7', 2]`。用 `activations` 取概率。
- 批量 3×1280 与逐片推理分数一致（绝对容差 1e-6，相对容差 1e-5）。
- 类别顺序为 danceable, not_danceable。
- ONNX SHA-256 为 `9ce9b8c44f1dd5df5ffc124e5d41d67acf254232c1b90c7e057e079ab7cead73`，JSON SHA-256 为 `589e61dc05f0d7935be4b5fa7ab4341e5dc7cfecc6898f83503558564790cd75`。
- 正类 danceable 的下标为 0（从 0 开始）。

## voice_instrumental

- 输入 `embeddings ['unk__6', 1280]`。
- 输出 `activations ['unk__7', 2]`。用 `activations` 取概率。
- 批量 3×1280 与逐片推理分数一致（绝对容差 1e-6，相对容差 1e-5）。
- 类别顺序为 instrumental, voice。
- ONNX SHA-256 为 `20155e4c439714b0c45c08644b73c8e12d9dccb173bd4ab9934bf1e5aee837ca`，JSON SHA-256 为 `43ac2c3b055dfaed20f6232e0f10636c287f1c5a6e5bd02c5585860031964c8f`。
- 正类 instrumental 的下标为 0（从 0 开始）。

## mtg_jamendo_moodtheme

- 输入 `embeddings ['unk__6', 1280]`。
- 输出 `activations ['unk__7', 56]`。用 `activations` 取概率。
- 批量 3×1280 与逐片推理分数一致（绝对容差 1e-6，相对容差 1e-5）。
- 类别顺序为 action, adventure, advertising, background, ballad, calm, children, christmas, commercial, cool, corporate, dark, deep, documentary, drama, dramatic, dream, emotional, energetic, epic, fast, film, fun, funny, game, groovy, happy, heavy, holiday, hopeful, inspiring, love, meditative, melancholic, melodic, motivational, movie, nature, party, positive, powerful, relaxing, retro, romantic, sad, sexy, slow, soft, soundscape, space, sport, summer, trailer, travel, upbeat, uplifting。
- ONNX SHA-256 为 `7d6270acaa5f4bba4b115a0d6849aca05ed6bd153dcb6d9da4f6ab9f99ef10ff`，JSON SHA-256 为 `d62cd90263e4d613fa7fcce7a831e339450394794af63685f96e065c1a896ab0`。

## mtg_jamendo_instrument

- 输入 `embeddings ['unk__6', 1280]`。
- 输出 `activations ['unk__7', 40]`。用 `activations` 取概率。
- 批量 3×1280 与逐片推理分数一致（绝对容差 1e-6，相对容差 1e-5）。
- 类别顺序为 accordion, acousticbassguitar, acousticguitar, bass, beat, bell, bongo, brass, cello, clarinet, classicalguitar, computer, doublebass, drummachine, drums, electricguitar, electricpiano, flute, guitar, harmonica, harp, horn, keyboard, oboe, orchestra, organ, pad, percussion, piano, pipeorgan, rhodes, sampler, saxophone, strings, synthesizer, trombone, trumpet, viola, violin, voice。
- ONNX SHA-256 为 `9ae2d9e763d66bd8eed654d1ac3aa171e6539cb8a0e11f3dcd53df1428980802`，JSON SHA-256 为 `7d02204c6451b5615e2968ec6364bbae3b915c886e608f05f00d3a38dc5177c4`。

