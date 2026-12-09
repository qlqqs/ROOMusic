#include <onnxruntime_c_api.h>

typedef struct {
    const OrtApi *api;
    OrtEnv *env;
    OrtSessionOptions *options;
    OrtSession *session;
    OrtMemoryInfo *memory;
} EmbedSession;

static OrtStatus *open_session(EmbedSession *s, const char *model) {
    const OrtApi *api = s->api;
    OrtStatus *status = api->CreateEnv(ORT_LOGGING_LEVEL_FATAL, "roomusic-embed", &s->env);
    if (status) return status;
    status = api->CreateSessionOptions(&s->options);
    if (status) return status;
    status = api->SetIntraOpNumThreads(s->options, 1);
    if (status) return status;
    status = api->SetInterOpNumThreads(s->options, 1);
    if (status) return status;
    status = api->CreateSession(s->env, model, s->options, &s->session);
    if (status) return status;
    return api->CreateCpuMemoryInfo(OrtArenaAllocator, OrtMemTypeDefault, &s->memory);
}

static void close_session(EmbedSession *s) {
    s->api->ReleaseMemoryInfo(s->memory);
    s->api->ReleaseSession(s->session);
    s->api->ReleaseSessionOptions(s->options);
    s->api->ReleaseEnv(s->env);
}

// 输入、输出张量仅在本次同步 Run 内借用 Go 的定长浮点数组。
static OrtStatus *infer(EmbedSession *s, float *patch, int64_t frames, int64_t bands,
                        float *embedding, int64_t dim) {
    const int64_t in_shape[] = {1, frames, bands}, out_shape[] = {1, dim};
    const char *input_name = "melspectrogram", *output_name = "embeddings";
    OrtValue *input = NULL, *output = NULL;
    const OrtApi *api = s->api;
    OrtStatus *status = api->CreateTensorWithDataAsOrtValue(s->memory, patch,
        frames * bands * sizeof(float), in_shape, 3, ONNX_TENSOR_ELEMENT_DATA_TYPE_FLOAT, &input);
    if (!status) {
        status = api->CreateTensorWithDataAsOrtValue(s->memory, embedding,
            dim * sizeof(float), out_shape, 2, ONNX_TENSOR_ELEMENT_DATA_TYPE_FLOAT, &output);
    }
    if (!status) {
        const OrtValue *inputs[] = {input};
        status = api->Run(s->session, NULL, &input_name, inputs, 1, &output_name, 1, &output);
    }
    api->ReleaseValue(output);
    api->ReleaseValue(input);
    return status;
}

static const char *status_message(EmbedSession *s, OrtStatus *status) {
    return s->api->GetErrorMessage(status);
}

static void release_status(EmbedSession *s, OrtStatus *status) {
    s->api->ReleaseStatus(status);
}

static const OrtApi *runtime_api(void) {
    return OrtGetApiBase()->GetApi(ORT_API_VERSION);
}

static const char *runtime_version(void) {
    return OrtGetApiBase()->GetVersionString();
}
