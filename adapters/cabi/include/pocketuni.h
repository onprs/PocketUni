#ifndef POCKETUNI_H
#define POCKETUNI_H

#include <stddef.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

/* 返回值约定：pocketuni_invoke / pocketuni_cancel */
#define POCKETUNI_OK                 0
#define POCKETUNI_ERR_INVALID_HANDLE (-1)
#define POCKETUNI_ERR_INVALID_ARGS   (-2)
#define POCKETUNI_ERR_OUT_OF_MEMORY  (-3)

/* 单次 C-ABI 输入缓冲最大字节上限（64 MiB） */
#define POCKETUNI_MAX_INPUT_BYTES    (64u * 1024u * 1024u)

/* 返回 C-ABI 版本号（当前为 1） */
uint32_t pocketuni_abi_version(void);

/*
 * 创建运行时实例。
 * config_json / config_len: 可选 JSON 格式的 bridge.RuntimeConfig（传 NULL/0 使用默认配置）。
 * err_out / err_len: 失败且 err_out != NULL 时，若分配成功则写入 UTF-8 JSON 错误（带 NUL 结尾），
 *                    非 NULL 的 *err_out 必须通过 pocketuni_bytes_free 释放。
 * 返回非 0 句柄表示成功；返回 0 表示失败。
 */
uint64_t pocketuni_runtime_new(
    const char* config_json, size_t config_len,
    char** err_out, size_t* err_len
);

/*
 * 释放运行时句柄，立即取消该实例下全部在途调用与后台抢活动任务并等待安全退出。
 */
void pocketuni_runtime_free(uint64_t handle);

/*
 * 同步执行一次 JSON-Envelope 命令（覆盖全部接口、离线原语及 grab.start/poll/stop）。
 * 耗时调用应由宿主置于后台线程 / IO 调度器 / Isolate 中执行，并可随时通过 pocketuni_cancel 取消。
 * 仅当返回 POCKETUNI_OK 时，*resp_out 为有效非 NULL 缓冲（完整 JSON 响应信封，含 ok=true 或 ok=false），
 * 调用方负责通过 pocketuni_bytes_free(*resp_out) 释放；返回任何非 0 错误码时保证 *resp_out == NULL。
 */
int32_t pocketuni_invoke(
    uint64_t handle,
    const char* req_json, size_t req_len,
    char** resp_out, size_t* resp_len
);

/*
 * 从任意线程协作式取消指定 call_id 对应的在途调用。
 * 返回 1 表示已触发取消，0 表示未找到该在途调用，
 * POCKETUNI_ERR_INVALID_HANDLE 表示句柄无效，POCKETUNI_ERR_INVALID_ARGS 表示参数或长度越界。
 */
int32_t pocketuni_cancel(
    uint64_t handle,
    const char* call_id, size_t call_id_len
);

/*
 * 释放所有由 pocketuni_runtime_new / pocketuni_invoke 分配返回的缓冲区（传入 NULL 安全无操作）。
 */
void pocketuni_bytes_free(char* ptr);

#ifdef __cplusplus
}
#endif

#endif /* POCKETUNI_H */
