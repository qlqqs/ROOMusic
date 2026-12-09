#include <onnxruntime_c_api.h>
#include <stdlib.h>

typedef struct {
    const OrtApi *api;
    OrtEnv *env;
    OrtSessionOptions *options;
    OrtMemoryInfo *memory;
} Runtime;

static OrtStatus *open_runtime(Runtime *r) {
    const OrtApi *api = r->api;
    OrtStatus *status = api->CreateEnv(ORT_LOGGING_LEVEL_FATAL, "roomusic-embed", &r->env);
    if (status) return status;
    status = api->CreateSessionOptions(&r->options);
    if (status) return status;
    status = api->SetIntraOpNumThreads(r->options, 1);
    if (status) return status;
    status = api->SetInterOpNumThreads(r->options, 1);
    if (status) return status;
    return api->CreateCpuMemoryInfo(OrtArenaAllocator, OrtMemTypeDefault, &r->memory);
}

static void close_runtime(Runtime *r) {
    r->api->ReleaseMemoryInfo(r->memory);
    r->api->ReleaseSessionOptions(r->options);
    r->api->ReleaseEnv(r->env);
}

static OrtStatus *open_model(Runtime *r, const char *path, OrtSession **model) {
    return r->api->CreateSession(r->env, path, r->options, model);
}

static void close_model(Runtime *r, OrtSession *model) {
    r->api->ReleaseSession(model);
}

static OrtStatus *tensor(Runtime *r, float *data, const int64_t *shape, size_t rank, OrtValue **value) {
    size_t size = sizeof(float);
    for (size_t i = 0; i < rank; i++) size *= shape[i];
    return r->api->CreateTensorWithDataAsOrtValue(r->memory, data, size, shape, rank,
        ONNX_TENSOR_ELEMENT_DATA_TYPE_FLOAT, value);
}

// 输入、输出张量仅在本次同步 Run 内借用 Go 的浮点数组。
static OrtStatus *infer_effnet(Runtime *r, OrtSession *model, float *patch, int64_t frames, int64_t bands,
                              float *embedding, int64_t dim, float *genres, int64_t genre_count) {
    const int64_t in_shape[] = {1, frames, bands}, vec_shape[] = {1, dim}, genre_shape[] = {1, genre_count};
    const char *input_name = "melspectrogram", *output_names[] = {"embeddings", "activations"};
    OrtValue *input = NULL, *outputs[2] = {NULL, NULL};
    OrtStatus *status = tensor(r, patch, in_shape, 3, &input);
    if (!status) status = tensor(r, embedding, vec_shape, 2, &outputs[0]);
    if (!status) status = tensor(r, genres, genre_shape, 2, &outputs[1]);
    if (!status) {
        const OrtValue *inputs[] = {input};
        status = r->api->Run(model, NULL, &input_name, inputs, 1, output_names, 2, outputs);
    }
    r->api->ReleaseValue(outputs[1]);
    r->api->ReleaseValue(outputs[0]);
    r->api->ReleaseValue(input);
    return status;
}

static OrtStatus *infer_head(Runtime *r, OrtSession *model, float *embeddings, int64_t n, int64_t dim,
                            float *scores, int64_t classes) {
    const int64_t in_shape[] = {n, dim}, out_shape[] = {n, classes};
    const char *input_name = "embeddings", *output_name = "activations";
    OrtValue *input = NULL, *output = NULL;
    OrtStatus *status = tensor(r, embeddings, in_shape, 2, &input);
    if (!status) status = tensor(r, scores, out_shape, 2, &output);
    if (!status) {
        const OrtValue *inputs[] = {input};
        status = r->api->Run(model, NULL, &input_name, inputs, 1, &output_name, 1, &output);
    }
    r->api->ReleaseValue(output);
    r->api->ReleaseValue(input);
    return status;
}

static const char *status_message(Runtime *r, OrtStatus *status) {
    return r->api->GetErrorMessage(status);
}

static void release_status(Runtime *r, OrtStatus *status) {
    r->api->ReleaseStatus(status);
}

static const OrtApi *runtime_api(void) {
    return OrtGetApiBase()->GetApi(ORT_API_VERSION);
}

static const char *runtime_version(void) {
    return OrtGetApiBase()->GetVersionString();
}
