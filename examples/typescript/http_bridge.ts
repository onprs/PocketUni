/**
 * TypeScript / Node.js 调用 pocketuni-bridge HTTP + SSE Sidecar 的最小示例。
 *
 * 启动 Sidecar：
 *   go run ./cmd/pocketuni-bridge serve --listen 127.0.0.1:18775
 */

interface BridgeError {
  code: string;
  message: string;
  http_status?: number;
  retryable: boolean;
  upstream_code?: number;
  details?: Record<string, unknown>;
}

interface EnvelopeResponse<T = unknown> {
  api_version: string;
  call_id?: string;
  ok: boolean;
  data?: T;
  error?: BridgeError;
}

export class PocketUniHTTPBridge {
  constructor(
    private readonly baseUrl = "http://127.0.0.1:18775",
    private readonly token?: string,
  ) {}

  private headers(): Record<string, string> {
    const h: Record<string, string> = { "Content-Type": "application/json" };
    if (this.token) {
      h["Authorization"] = `Bearer ${this.token}`;
    }
    return h;
  }

  async invoke<T = unknown>(
    method: string,
    payload?: Record<string, unknown>,
    handle?: number,
    callId?: string,
  ): Promise<EnvelopeResponse<T>> {
    const resp = await fetch(`${this.baseUrl}/v1/invoke`, {
      method: "POST",
      headers: this.headers(),
      body: JSON.stringify({
        handle,
        api_version: "v1",
        call_id: callId,
        method,
        payload,
      }),
    });
    return (await resp.json()) as EnvelopeResponse<T>;
  }

  async startGrab(params: Record<string, unknown>, handle?: number): Promise<EnvelopeResponse<{ job_id: string }>> {
    const resp = await fetch(`${this.baseUrl}/v1/jobs`, {
      method: "POST",
      headers: this.headers(),
      body: JSON.stringify({ handle, method: "grab.run", params }),
    });
    return (await resp.json()) as EnvelopeResponse<{ job_id: string }>;
  }

  sseUrl(jobId: string, handle?: number, afterSeq = 0): string {
    const q = new URLSearchParams({ after_seq: String(afterSeq) });
    if (handle) q.set("handle", String(handle));
    return `${this.baseUrl}/v1/jobs/${encodeURIComponent(jobId)}/stream?${q.toString()}`;
  }
}

export async function runDemo(): Promise<void> {
  const bridge = new PocketUniHTTPBridge();
  const meta = await bridge.invoke<{ api_version: string; methods: string[] }>("meta.info");
  console.log("Bridge meta:", meta.data?.api_version, "methods:", meta.data?.methods.length);
  const sig = await bridge.invoke<{ sign: string }>("sign.generate", { client: "web" });
  console.log("Generated X-Sign:", sig.data?.sign);
}
