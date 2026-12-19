"""Python 通过 pocketuni-bridge stdio 子进程调用 PocketUni 内核的最小示例。

运行前请先编译桥接二进制：
  go build -o pocketuni-bridge ./cmd/pocketuni-bridge
  python3 examples/python/stdio_bridge.py ./pocketuni-bridge
"""

from __future__ import annotations

import json
import subprocess
import sys


class PocketUniStdioClient:
    def __init__(self, binary: str, config: dict | None = None) -> None:
        cmd = [binary, "stdio"]
        if config:
            cmd.extend(["--config-json", json.dumps(config)])
        self._proc = subprocess.Popen(
            cmd,
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            text=True,
            encoding="utf-8",
            bufsize=1,
        )
        self._seq = 0

    def invoke(self, method: str, payload: dict | None = None) -> dict:
        self._seq += 1
        call_id = f"py-{self._seq}"
        req = {"api_version": "v1", "call_id": call_id, "method": method}
        if payload is not None:
            req["payload"] = payload
        assert self._proc.stdin is not None and self._proc.stdout is not None
        self._proc.stdin.write(json.dumps(req, ensure_ascii=False) + "\n")
        self._proc.stdin.flush()
        while True:
            line = self._proc.stdout.readline()
            if not line:
                raise RuntimeError("pocketuni-bridge 已提前退出")
            msg = json.loads(line)
            if "event" in msg:
                print("[event]", msg["event"])
                continue
            if msg.get("call_id") == call_id:
                return msg

    def close(self) -> None:
        if self._proc.stdin:
            self._proc.stdin.close()
        self._proc.wait(timeout=5)


def main() -> None:
    binary = sys.argv[1] if len(sys.argv) > 1 else "./pocketuni-bridge"
    client = PocketUniStdioClient(binary)
    try:
        meta = client.invoke("meta.info")
        print("meta:", meta["data"]["api_version"], "methods:", len(meta["data"]["methods"]))
        signed = client.invoke("sign.generate", {"client": "web"})
        print("X-Sign:", signed["data"]["sign"])
    finally:
        client.close()


if __name__ == "__main__":
    main()
