/*
 * Minimal ONNX Runtime C API dynamic-loader shim for Framely native OCR & translation.
 *
 * Compiled against the official onnxruntime_c_api.h so every OrtApi function pointer
 * offset is verified by the C compiler across ONNX Runtime releases (v17+).
 */
#include <onnxruntime_c_api.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <stdio.h>

#ifdef _WIN32
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
typedef HMODULE lib_handle_t;
#else
#include <dlfcn.h>
typedef void* lib_handle_t;
#endif

typedef const OrtApiBase* (ORT_API_CALL *ort_get_api_base_fn)(void);

typedef struct FramelyOrt {
    lib_handle_t lib;
    const OrtApi* api;
    OrtEnv* env;
    OrtMemoryInfo* mem_info;
    OrtAllocator* allocator;
} FramelyOrt;

typedef struct FramelySession {
    FramelyOrt* rt;
    OrtSession* session;
    char* input_name;
    char* output_name;
} FramelySession;

static void set_err(char* err_buf, size_t err_len, const char* msg) {
    if (!err_buf || err_len == 0) return;
    if (!msg) msg = "unknown ONNX Runtime error";
    snprintf(err_buf, err_len, "%s", msg);
}

static int check_status(const OrtApi* api, OrtStatus* st, char* err_buf, size_t err_len) {
    if (!st) return 0;
    const char* msg = api->GetErrorMessage(st);
    set_err(err_buf, err_len, msg);
    api->ReleaseStatus(st);
    return -1;
}

static void ignore_status(const OrtApi* api, OrtStatus* st) {
    if (st) api->ReleaseStatus(st);
}

#ifdef _WIN32
static wchar_t* utf8_to_wide(const char* s) {
    int n = MultiByteToWideChar(CP_UTF8, 0, s, -1, NULL, 0);
    if (n <= 0) return NULL;
    wchar_t* w = (wchar_t*)malloc((size_t)n * sizeof(wchar_t));
    if (!w) return NULL;
    MultiByteToWideChar(CP_UTF8, 0, s, -1, w, n);
    return w;
}
#endif

static void close_lib(lib_handle_t lib) {
    if (!lib) return;
#ifdef _WIN32
    FreeLibrary(lib);
#else
    dlclose(lib);
#endif
}

FramelyOrt* framely_ort_init(const char* lib_path, char* err_buf, size_t err_len) {
    lib_handle_t lib = NULL;
    ort_get_api_base_fn get_base = NULL;

#ifdef _WIN32
    wchar_t* wpath = utf8_to_wide(lib_path);
    if (!wpath) {
        set_err(err_buf, err_len, "failed to convert library path to UTF-16");
        return NULL;
    }
    lib = LoadLibraryW(wpath);
    free(wpath);
    if (!lib) {
        set_err(err_buf, err_len, "LoadLibraryW failed for onnxruntime.dll");
        return NULL;
    }
    get_base = (ort_get_api_base_fn)GetProcAddress(lib, "OrtGetApiBase");
#else
    lib = dlopen(lib_path, RTLD_NOW | RTLD_LOCAL);
    if (!lib) {
        set_err(err_buf, err_len, dlerror());
        return NULL;
    }
    get_base = (ort_get_api_base_fn)dlsym(lib, "OrtGetApiBase");
#endif

    if (!get_base) {
        set_err(err_buf, err_len, "OrtGetApiBase symbol not found in onnxruntime library");
        close_lib(lib);
        return NULL;
    }

    const OrtApiBase* base = get_base();
    if (!base) {
        set_err(err_buf, err_len, "OrtGetApiBase returned NULL");
        close_lib(lib);
        return NULL;
    }
    const OrtApi* api = base->GetApi(ORT_API_VERSION);
    if (!api) {
        api = base->GetApi(17);
    }
    if (!api) {
        set_err(err_buf, err_len, "incompatible ONNX Runtime C API version");
        close_lib(lib);
        return NULL;
    }

    FramelyOrt* rt = (FramelyOrt*)calloc(1, sizeof(FramelyOrt));
    if (!rt) {
        set_err(err_buf, err_len, "out of memory");
        close_lib(lib);
        return NULL;
    }
    rt->lib = lib;
    rt->api = api;

    if (check_status(api, api->CreateEnv(ORT_LOGGING_LEVEL_ERROR, "framely", &rt->env), err_buf, err_len) != 0) {
        close_lib(lib);
        free(rt);
        return NULL;
    }
    ignore_status(api, api->DisableTelemetryEvents(rt->env));
    if (check_status(api, api->CreateCpuMemoryInfo(OrtArenaAllocator, OrtMemTypeDefault, &rt->mem_info), err_buf, err_len) != 0) {
        api->ReleaseEnv(rt->env);
        close_lib(lib);
        free(rt);
        return NULL;
    }
    if (check_status(api, api->GetAllocatorWithDefaultOptions(&rt->allocator), err_buf, err_len) != 0) {
        api->ReleaseMemoryInfo(rt->mem_info);
        api->ReleaseEnv(rt->env);
        close_lib(lib);
        free(rt);
        return NULL;
    }
    return rt;
}

void framely_ort_shutdown(FramelyOrt* rt) {
    if (!rt) return;
    if (rt->mem_info) rt->api->ReleaseMemoryInfo(rt->mem_info);
    if (rt->env) rt->api->ReleaseEnv(rt->env);
    close_lib(rt->lib);
    free(rt);
}

FramelySession* framely_ort_load_session(FramelyOrt* rt, const char* model_path, int intra_threads, int use_arena, char* err_buf, size_t err_len) {
    if (!rt || !model_path) {
        set_err(err_buf, err_len, "invalid runtime or model path");
        return NULL;
    }
    const OrtApi* api = rt->api;
    OrtSessionOptions* opts = NULL;
    if (check_status(api, api->CreateSessionOptions(&opts), err_buf, err_len) != 0) {
        return NULL;
    }
    if (intra_threads > 0) {
        ignore_status(api, api->SetIntraOpNumThreads(opts, intra_threads));
    }
    ignore_status(api, api->SetInterOpNumThreads(opts, 1));
    ignore_status(api, api->SetSessionGraphOptimizationLevel(opts, ORT_ENABLE_ALL));
    if (!use_arena) ignore_status(api, api->DisableCpuMemArena(opts));

    OrtSession* session = NULL;
#ifdef _WIN32
    wchar_t* wpath = utf8_to_wide(model_path);
    if (!wpath) {
        api->ReleaseSessionOptions(opts);
        set_err(err_buf, err_len, "failed to convert model path to UTF-16");
        return NULL;
    }
    OrtStatus* st = api->CreateSession(rt->env, wpath, opts, &session);
    free(wpath);
#else
    OrtStatus* st = api->CreateSession(rt->env, model_path, opts, &session);
#endif
    api->ReleaseSessionOptions(opts);
    if (check_status(api, st, err_buf, err_len) != 0) {
        return NULL;
    }

    char* in_name = NULL;
    char* out_name = NULL;
    if (check_status(api, api->SessionGetInputName(session, 0, rt->allocator, &in_name), err_buf, err_len) != 0) {
        api->ReleaseSession(session);
        return NULL;
    }
    if (check_status(api, api->SessionGetOutputName(session, 0, rt->allocator, &out_name), err_buf, err_len) != 0) {
        ignore_status(api, api->AllocatorFree(rt->allocator, in_name));
        api->ReleaseSession(session);
        return NULL;
    }

    FramelySession* s = (FramelySession*)calloc(1, sizeof(FramelySession));
    if (!s) {
        ignore_status(api, api->AllocatorFree(rt->allocator, in_name));
        ignore_status(api, api->AllocatorFree(rt->allocator, out_name));
        api->ReleaseSession(session);
        set_err(err_buf, err_len, "out of memory");
        return NULL;
    }
    s->rt = rt;
    s->session = session;
    s->input_name = in_name;
    s->output_name = out_name;
    return s;
}

void framely_ort_free_session(FramelySession* s) {
    if (!s) return;
    const OrtApi* api = s->rt->api;
    if (s->input_name) ignore_status(api, api->AllocatorFree(s->rt->allocator, s->input_name));
    if (s->output_name) ignore_status(api, api->AllocatorFree(s->rt->allocator, s->output_name));
    if (s->session) api->ReleaseSession(s->session);
    free(s);
}

char* framely_ort_lookup_meta(FramelySession* s, const char* key, char* err_buf, size_t err_len) {
    if (!s || !key) return NULL;
    const OrtApi* api = s->rt->api;
    OrtModelMetadata* meta = NULL;
    if (check_status(api, api->SessionGetModelMetadata(s->session, &meta), err_buf, err_len) != 0) {
        return NULL;
    }
    char* val = NULL;
    OrtStatus* st = api->ModelMetadataLookupCustomMetadataMap(meta, s->rt->allocator, key, &val);
    api->ReleaseModelMetadata(meta);
    if (check_status(api, st, err_buf, err_len) != 0) {
        return NULL;
    }
    if (!val) return NULL;
    size_t n = strlen(val);
    char* copy = (char*)malloc(n + 1);
    if (copy) memcpy(copy, val, n + 1);
    ignore_status(api, api->AllocatorFree(s->rt->allocator, val));
    return copy;
}

void framely_ort_free_buffer(void* ptr) {
    free(ptr);
}

static int extract_f32_output(const OrtApi* api, OrtValue* out_val,
                              float** out_data, size_t* out_count,
                              int64_t* out_shape, size_t* out_rank, size_t max_rank,
                              char* err_buf, size_t err_len) {
    OrtTensorTypeAndShapeInfo* info = NULL;
    if (check_status(api, api->GetTensorTypeAndShape(out_val, &info), err_buf, err_len) != 0) {
        return -1;
    }
    size_t dims = 0;
    if (check_status(api, api->GetDimensionsCount(info, &dims), err_buf, err_len) != 0) {
        api->ReleaseTensorTypeAndShapeInfo(info);
        return -1;
    }
    if (dims > max_rank) {
        api->ReleaseTensorTypeAndShapeInfo(info);
        set_err(err_buf, err_len, "output tensor rank exceeds buffer");
        return -1;
    }
    if (check_status(api, api->GetDimensions(info, out_shape, dims), err_buf, err_len) != 0) {
        api->ReleaseTensorTypeAndShapeInfo(info);
        return -1;
    }
    size_t count = 0;
    if (check_status(api, api->GetTensorShapeElementCount(info, &count), err_buf, err_len) != 0) {
        api->ReleaseTensorTypeAndShapeInfo(info);
        return -1;
    }
    api->ReleaseTensorTypeAndShapeInfo(info);

    float* raw = NULL;
    if (check_status(api, api->GetTensorMutableData(out_val, (void**)&raw), err_buf, err_len) != 0) {
        return -1;
    }
    float* copy = (float*)malloc(count * sizeof(float));
    if (!copy && count > 0) {
        set_err(err_buf, err_len, "out of memory copying output tensor");
        return -1;
    }
    if (count > 0) {
        memcpy(copy, raw, count * sizeof(float));
    }
    *out_data = copy;
    *out_count = count;
    *out_rank = dims;
    return 0;
}

int framely_ort_run_f32(FramelySession* s,
                        const float* in_data, size_t in_count,
                        const int64_t* in_shape, size_t in_rank,
                        float** out_data, size_t* out_count,
                        int64_t* out_shape, size_t* out_rank, size_t max_rank,
                        char* err_buf, size_t err_len) {
    const OrtApi* api = s->rt->api;
    OrtValue* in_val = NULL;
    if (check_status(api, api->CreateTensorWithDataAsOrtValue(
            s->rt->mem_info, (void*)in_data, in_count * sizeof(float),
            in_shape, in_rank, ONNX_TENSOR_ELEMENT_DATA_TYPE_FLOAT, &in_val), err_buf, err_len) != 0) {
        return -1;
    }
    const char* in_names[1] = { s->input_name };
    const char* out_names[1] = { s->output_name };
    OrtValue* out_val = NULL;
    OrtStatus* st = api->Run(s->session, NULL, in_names, (const OrtValue* const*)&in_val, 1, out_names, 1, &out_val);
    api->ReleaseValue(in_val);
    if (check_status(api, st, err_buf, err_len) != 0) {
        return -1;
    }
    int rc = extract_f32_output(api, out_val, out_data, out_count, out_shape, out_rank, max_rank, err_buf, err_len);
    api->ReleaseValue(out_val);
    return rc;
}

int framely_ort_run_marian_encoder(FramelySession* s,
                                   const int64_t* input_ids, const int64_t* attention_mask,
                                   int64_t batch, int64_t seq_len,
                                   float** out_data, size_t* out_count,
                                   int64_t* out_shape, size_t* out_rank, size_t max_rank,
                                   char* err_buf, size_t err_len) {
    const OrtApi* api = s->rt->api;
    int64_t shape[2] = { batch, seq_len };
    size_t elem_count = (size_t)(batch * seq_len);
    OrtValue* ids_val = NULL;
    OrtValue* mask_val = NULL;
    if (check_status(api, api->CreateTensorWithDataAsOrtValue(
            s->rt->mem_info, (void*)input_ids, elem_count * sizeof(int64_t),
            shape, 2, ONNX_TENSOR_ELEMENT_DATA_TYPE_INT64, &ids_val), err_buf, err_len) != 0) {
        return -1;
    }
    if (check_status(api, api->CreateTensorWithDataAsOrtValue(
            s->rt->mem_info, (void*)attention_mask, elem_count * sizeof(int64_t),
            shape, 2, ONNX_TENSOR_ELEMENT_DATA_TYPE_INT64, &mask_val), err_buf, err_len) != 0) {
        api->ReleaseValue(ids_val);
        return -1;
    }
    const char* in_names[2] = { "input_ids", "attention_mask" };
    const OrtValue* ins[2] = { ids_val, mask_val };
    const char* out_names[1] = { s->output_name };
    OrtValue* out_val = NULL;
    OrtStatus* st = api->Run(s->session, NULL, in_names, ins, 2, out_names, 1, &out_val);
    api->ReleaseValue(ids_val);
    api->ReleaseValue(mask_val);
    if (check_status(api, st, err_buf, err_len) != 0) {
        return -1;
    }
    int rc = extract_f32_output(api, out_val, out_data, out_count, out_shape, out_rank, max_rank, err_buf, err_len);
    api->ReleaseValue(out_val);
    return rc;
}

// One cache per batch. Keep OrtValue ownership in the runtime, including
// encoder K/V which are produced only by the first (full-prefix) graph.
#define MAX_KV_LAYERS 24
typedef struct {
    FramelySession *step;
    size_t layers;
    OrtValue *values[4 * MAX_KV_LAYERS];
} FramelyKV;

FramelyKV *framely_kv_new(FramelySession *step) {
    const OrtApi *api = step->rt->api;
    size_t count = 0;
    OrtStatus *st = api->SessionGetInputCount(step->session, &count);
    if (st) {
        api->ReleaseStatus(st);
        return NULL;
    }
    if (count < 6 || count > 2 + 4 * MAX_KV_LAYERS || (count - 2) % 4) return NULL;
    FramelyKV *kv = (FramelyKV *)calloc(1, sizeof(*kv));
    if (kv) {
        kv->step = step;
        kv->layers = (count - 2) / 4;
    }
    return kv;
}

void framely_kv_free(FramelyKV *kv) {
    if (!kv) return;
    for (size_t i = 0; i < 4 * kv->layers; ++i) {
        if (kv->values[i]) kv->step->rt->api->ReleaseValue(kv->values[i]);
    }
    free(kv);
}

static OrtStatus *run_cached(FramelyKV *kv, FramelySession *first,
                             OrtValue *ids, OrtValue *mask, OrtValue *hidden, OrtValue **logits) {
    const OrtApi *api = first->rt->api;
    const int incremental = kv->values[0] != NULL;
    FramelySession *s = incremental ? kv->step : first;
    const char *inputs[3 + 4 * MAX_KV_LAYERS] = {"input_ids", "encoder_attention_mask", "encoder_hidden_states"};
    const OrtValue *values[3 + 4 * MAX_KV_LAYERS] = {ids, mask, hidden};
    const char *outputs[1 + 4 * MAX_KV_LAYERS] = {s->output_name};
    OrtValue *result[1 + 4 * MAX_KV_LAYERS] = {NULL};
    char past[4 * MAX_KV_LAYERS][48], present[4 * MAX_KV_LAYERS][48];
    const char *suffix[] = {"decoder.key", "decoder.value", "encoder.key", "encoder.value"};
    size_t in_count = incremental ? 2 : 3;
    size_t out_count = 1;
    for (size_t i = 0; i < 4 * kv->layers; ++i) {
        if (incremental) {
            snprintf(past[i], sizeof(past[i]), "past_key_values.%u.%s", (unsigned)(i / 4), suffix[i % 4]);
            inputs[in_count] = past[i];
            values[in_count++] = kv->values[i];
            if (i % 4 >= 2) continue;
        }
        snprintf(present[i], sizeof(present[i]), "present.%u.%s", (unsigned)(i / 4), suffix[i % 4]);
        outputs[out_count++] = present[i];
    }
    OrtStatus *st = api->Run(s->session, NULL, inputs, values, in_count, outputs, out_count, result);
    if (st) {
        for (size_t i = 0; i < out_count; ++i) {
            if (result[i]) api->ReleaseValue(result[i]);
        }
        return st;
    }
    *logits = result[0];
    size_t next = 1;
    for (size_t i = 0; i < 4 * kv->layers; ++i) {
        if (incremental && i % 4 >= 2) continue;
        if (kv->values[i]) api->ReleaseValue(kv->values[i]);
        kv->values[i] = result[next++];
    }
    return NULL;
}

int framely_ort_run_marian_decoder_argmax(FramelySession* s, FramelyKV* kv,
                                          const int64_t* input_ids, int64_t batch, int64_t dec_len,
                                          const int64_t* enc_mask, int64_t enc_len,
                                          const float* enc_hidden, int64_t hidden_dim,
                                          int64_t pad_id, int64_t* out_next_ids,
                                          char* err_buf, size_t err_len) {
    const OrtApi* api = s->rt->api;
    int64_t dec_shape[2] = { batch, dec_len };
    int64_t mask_shape[2] = { batch, enc_len };
    int64_t hid_shape[3] = { batch, enc_len, hidden_dim };

    OrtValue* ids_val = NULL;
    OrtValue* mask_val = NULL;
    OrtValue* hid_val = NULL;
    if (check_status(api, api->CreateTensorWithDataAsOrtValue(
            s->rt->mem_info, (void*)input_ids, (size_t)(batch * dec_len) * sizeof(int64_t),
            dec_shape, 2, ONNX_TENSOR_ELEMENT_DATA_TYPE_INT64, &ids_val), err_buf, err_len) != 0) {
        return -1;
    }
    if (check_status(api, api->CreateTensorWithDataAsOrtValue(
            s->rt->mem_info, (void*)enc_mask, (size_t)(batch * enc_len) * sizeof(int64_t),
            mask_shape, 2, ONNX_TENSOR_ELEMENT_DATA_TYPE_INT64, &mask_val), err_buf, err_len) != 0) {
        api->ReleaseValue(ids_val);
        return -1;
    }
    if ((!kv || !kv->values[0]) && check_status(api, api->CreateTensorWithDataAsOrtValue(
            s->rt->mem_info, (void*)enc_hidden, (size_t)(batch * enc_len * hidden_dim) * sizeof(float),
            hid_shape, 3, ONNX_TENSOR_ELEMENT_DATA_TYPE_FLOAT, &hid_val), err_buf, err_len) != 0) {
        api->ReleaseValue(ids_val);
        api->ReleaseValue(mask_val);
        return -1;
    }
    const char* in_names[3] = { "input_ids", "encoder_attention_mask", "encoder_hidden_states" };
    const OrtValue* ins[3] = { ids_val, mask_val, hid_val };
    const char* out_names[1] = { s->output_name };
    OrtValue* out_val = NULL;
    OrtStatus* st = kv ? run_cached(kv, s, ids_val, mask_val, hid_val, &out_val)
                       : api->Run(s->session, NULL, in_names, ins, 3, out_names, 1, &out_val);
    api->ReleaseValue(ids_val);
    api->ReleaseValue(mask_val);
    if (hid_val) api->ReleaseValue(hid_val);
    if (check_status(api, st, err_buf, err_len) != 0) {
        return -1;
    }

    OrtTensorTypeAndShapeInfo* info = NULL;
    if (check_status(api, api->GetTensorTypeAndShape(out_val, &info), err_buf, err_len) != 0) {
        api->ReleaseValue(out_val);
        return -1;
    }
    size_t dims = 0;
    if (check_status(api, api->GetDimensionsCount(info, &dims), err_buf, err_len) != 0) {
        api->ReleaseTensorTypeAndShapeInfo(info);
        api->ReleaseValue(out_val);
        return -1;
    }
    ONNXTensorElementDataType dtype;
    if (check_status(api, api->GetTensorElementType(info, &dtype), err_buf, err_len) != 0 ||
        dtype != ONNX_TENSOR_ELEMENT_DATA_TYPE_FLOAT) {
        api->ReleaseTensorTypeAndShapeInfo(info);
        api->ReleaseValue(out_val);
        set_err(err_buf, err_len, "expected float32 logits");
        return -1;
    }
    int64_t shape[8] = {0};
    if (dims != 3 || check_status(api, api->GetDimensions(info, shape, dims), err_buf, err_len) != 0) {
        api->ReleaseTensorTypeAndShapeInfo(info);
        api->ReleaseValue(out_val);
        if (dims != 3) {
            set_err(err_buf, err_len, "invalid Marian decoder output rank");
        }
        return -1;
    }
    api->ReleaseTensorTypeAndShapeInfo(info);

    if (shape[0] != batch || shape[1] != dec_len || shape[2] <= 0) {
        api->ReleaseValue(out_val);
        set_err(err_buf, err_len, "unexpected Marian decoder output shape");
        return -1;
    }
    float* raw = NULL;
    if (check_status(api, api->GetTensorMutableData(out_val, (void**)&raw), err_buf, err_len) != 0) {
        api->ReleaseValue(out_val);
        return -1;
    }
    size_t vocab_size = (size_t)shape[2];
    size_t dec_steps = (size_t)dec_len;
    for (int64_t r = 0; r < batch; r++) {
        const float* step = raw + ((size_t)r * dec_steps + (dec_steps - 1)) * vocab_size;
        int64_t best_id = 0;
        int found = 0;
        float best_val = 0.0f;
        for (size_t vid = 0; vid < vocab_size; vid++) {
            if ((int64_t)vid == pad_id) {
                continue;
            }
            float val = step[vid];
            if (!found || val > best_val) {
                best_val = val;
                best_id = (int64_t)vid;
                found = 1;
            }
        }
        out_next_ids[r] = best_id;
    }
    api->ReleaseValue(out_val);
    return 0;
}
