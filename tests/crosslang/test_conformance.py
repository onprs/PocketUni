"""跨语言契约一致性、pocketuni-bridge stdio 与 C-ABI ctypes 自动化黑盒验收测试。

仅依赖 Python 3 标准库，可在 Linux / macOS / Windows 上直接运行：
  python3 tests/crosslang/test_conformance.py
可选环境变量：
  POCKETUNI_BRIDGE_BIN  指向编译好的 pocketuni-bridge 可执行文件，启用 stdio 端到端校验
  POCKETUNI_CABI_LIB    指向编译好的 libpocketuni.so / .dylib / .dll，启用 ctypes C-ABI 端到端校验
"""

from __future__ import annotations

import ctypes
import http.server
import json
import os
import re
import subprocess
import threading
import unittest
from pathlib import Path

ROOT_DIR = Path(__file__).resolve().parents[2]
SPEC_DIR = ROOT_DIR / "spec" / "v1"


class _MockPocketUniHandler(http.server.BaseHTTPRequestHandler):
    def log_message(self, format: str, *args: object) -> None:
        return

    def _send_json(self, payload: dict) -> None:
        raw = json.dumps(payload, ensure_ascii=False).encode("utf-8")
        self.send_response(200)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def do_GET(self) -> None:
        if self.path == "/uc/school/list":
            self._send_json(
                {
                    "code": 0,
                    "message": "成功",
                    "data": {"list": [{"id": 208754666766336, "name": "黑盒测试大学", "short": "HHCS"}]},
                }
            )
            return
        self.send_error(404)

    def do_POST(self) -> None:
        length = int(self.headers.get("Content-Length", "0"))
        _ = self.rfile.read(length) if length > 0 else b""
        if self.path == "/uc/user/login":
            self._send_json(
                {
                    "code": 0,
                    "message": "成功",
                    "data": {
                        "token": "py_tok_001",
                        "sid": 208754666766336,
                        "deadline": 1999999999,
                        "baseUserInfo": {"id": 1, "username": "pyuser", "realname": "跨语言测试"},
                    },
                }
            )
            return
        if self.path == "/apis/activity/list":
            self._send_json(
                {
                    "code": 0,
                    "message": "成功",
                    "data": {
                        "pageInfo": {"count": 1, "total": 1, "page": 1, "limit": 10},
                        "list": [{"id": 12345, "name": "跨语言测试活动", "statusName": "未开始"}],
                    },
                }
            )
            return
        self.send_error(404)


class CrossLanguageConformanceTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        cls.x_sign = json.loads((SPEC_DIR / "vectors" / "x_sign.json").read_text(encoding="utf-8"))
        cls.time_vec = json.loads((SPEC_DIR / "vectors" / "time_parse.json").read_text(encoding="utf-8"))
        cls.materials_vec = json.loads((SPEC_DIR / "vectors" / "materials.json").read_text(encoding="utf-8"))
        cls.grab_retry_vec = json.loads((SPEC_DIR / "vectors" / "grab_retry.json").read_text(encoding="utf-8"))
        cls.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), _MockPocketUniHandler)
        cls.base_url = f"http://127.0.0.1:{cls.server.server_port}"
        cls.server_thread = threading.Thread(target=cls.server.serve_forever, daemon=True)
        cls.server_thread.start()

    @classmethod
    def tearDownClass(cls) -> None:
        cls.server.shutdown()
        cls.server.server_close()

    def test_error_codes_parity_between_go_and_schema(self) -> None:
        go_src = (ROOT_DIR / "errors.go").read_text(encoding="utf-8")
        go_codes = set(re.findall(r'Code[A-Za-z0-9]+\s*=\s*"([a-z0-9_]+)"', go_src))
        schema = json.loads((SPEC_DIR / "schema" / "error.schema.json").read_text(encoding="utf-8"))
        schema_codes = set(schema["properties"]["code"]["enum"])
        self.assertGreaterEqual(len(go_codes), 16)
        self.assertEqual(go_codes, schema_codes, "Go 错误码枚举与 error.schema.json 必须完全一致")

    def test_all_json_schemas_and_vectors_valid(self) -> None:
        schemas = sorted((SPEC_DIR / "schema").glob("*.json"))
        self.assertGreaterEqual(len(schemas), 3)
        for path in schemas:
            doc = json.loads(path.read_text(encoding="utf-8"))
            self.assertIn("$schema", doc, f"{path.name} 缺少 $schema")
        vectors = sorted((SPEC_DIR / "vectors").glob("*.json"))
        self.assertEqual(len(vectors), 6)
        for path in vectors:
            doc = json.loads(path.read_text(encoding="utf-8"))
            self.assertEqual(doc.get("version"), 1, f"{path.name} 缺少有效 version")

    def test_header_has_no_leaked_internal_symbols(self) -> None:
        header = (ROOT_DIR / "adapters" / "cabi" / "include" / "pocketuni.h").read_text(encoding="utf-8")
        for sym in (
            "pocketuni_abi_version",
            "pocketuni_runtime_new",
            "pocketuni_runtime_free",
            "pocketuni_invoke",
            "pocketuni_cancel",
            "pocketuni_bytes_free",
        ):
            self.assertIn(sym, header)
        self.assertNotIn("static inline", header)

    def test_stdio_bridge_conformance(self) -> None:
        bin_path = os.environ.get("POCKETUNI_BRIDGE_BIN", "").strip()
        if not bin_path:
            self.skipTest("未设置 POCKETUNI_BRIDGE_BIN")

        cfg = json.dumps({"base_url": self.base_url, "device": "python"})
        proc = subprocess.Popen(
            [bin_path, "stdio", "--config-json", cfg],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            text=True,
            encoding="utf-8",
            bufsize=1,
        )
        assert proc.stdin is not None and proc.stdout is not None
        seq = 0

        def call(method: str, payload: dict | None = None) -> dict:
            nonlocal seq
            seq += 1
            cid = f"stdio-{seq}"
            req = {"api_version": "v1", "call_id": cid, "method": method}
            if payload is not None:
                req["payload"] = payload
            proc.stdin.write(json.dumps(req, ensure_ascii=False) + "\n")
            proc.stdin.flush()
            while True:
                line = proc.stdout.readline()
                self.assertTrue(line, "pocketuni-bridge 提前退出")
                msg = json.loads(line)
                if "event" in msg:
                    continue
                if msg.get("call_id") == cid:
                    return msg

        try:
            meta = call("meta.info")
            self.assertTrue(meta["ok"])
            self.assertEqual(meta["data"]["api_version"], "v1")
            self.assertEqual(meta["data"]["abi_version"], 1)

            for tc in self.x_sign["validCases"]:
                gen = call(
                    "sign.generate",
                    {
                        "key_hex": tc["keyHex"],
                        "iv_hex": tc["ivHex"],
                        "echo": tc["echo"],
                        "timestamp": int(tc["timestamp"]),
                        "client": tc["client"],
                    },
                )
                self.assertTrue(gen["ok"], tc["name"])
                self.assertEqual(gen["data"]["sign"], tc["expectedBase64"], tc["name"])
                ver = call("sign.verify", {"sign": tc["expectedBase64"], "key_hex": tc["keyHex"]})
                self.assertTrue(ver["ok"], tc["name"])
                self.assertEqual(ver["data"]["echo"], tc["echo"])
                self.assertEqual(ver["data"]["client"], tc["client"])

            for tc in self.x_sign["invalidDecodeCases"]:
                ver = call("sign.verify", {"sign": tc["base64"], "key_hex": tc["keyHex"]})
                self.assertFalse(ver["ok"], tc["name"])

            for tc in self.time_vec["parseCases"]:
                res = call("time.parse", {"value": tc["input"]})
                self.assertTrue(res["ok"], tc["name"])
                self.assertEqual(res["data"]["unix_seconds"], tc["expectUnixSeconds"])

            for tc in self.time_vec["offsetCases"]:
                res = call(
                    "time.estimate_offset",
                    {
                        "request_start_unix_ms": tc["requestStartUnixMs"],
                        "request_end_unix_ms": tc["requestEndUnixMs"],
                        "server_timestamp_seconds": tc["serverTimestampSeconds"],
                    },
                )
                self.assertTrue(res["ok"], tc["name"])
                self.assertEqual(res["data"]["offset_ms"], tc["expectOffsetMs"])

            for tc in self.materials_vec["cases"]:
                res = call("materials.prepare", {"fields": tc["fields"], "answers": tc["answers"]})
                if tc["expectError"]:
                    self.assertFalse(res["ok"], tc["name"])
                else:
                    self.assertTrue(res["ok"], tc["name"])
                    self.assertEqual(res["data"]["answers"], tc["expectPrepared"])

            for tc in self.grab_retry_vec["cases"]:
                res = call(
                    "grab.is_retryable",
                    {
                        "kind": tc["kind"],
                        "code": tc.get("code", 0),
                        "http_status": tc.get("httpStatus", 0),
                        "message": tc.get("message", ""),
                    },
                )
                self.assertTrue(res["ok"], tc["name"])
                self.assertEqual(res["data"]["retryable"], tc["expectRetryable"], tc["name"])

            # 端到端 HTTP Mock 验证
            schools = call("school.list")
            self.assertTrue(schools["ok"])
            self.assertEqual(schools["data"]["list"][0]["name"], "黑盒测试大学")

            login = call("auth.login", {"userName": "pyuser", "password": "secret", "sid": 208754666766336})
            self.assertTrue(login["ok"])
            self.assertEqual(login["data"]["token"], "py_tok_001")

            acts = call("activity.list", {"page": 1, "limit": 10})
            self.assertTrue(acts["ok"])
            self.assertEqual(acts["data"]["list"][0]["id"], 12345)
        finally:
            if proc.stdin:
                proc.stdin.close()
            if proc.stdout:
                proc.stdout.close()
            proc.wait(timeout=5)

    def test_cabi_ctypes_conformance(self) -> None:
        lib_path = os.environ.get("POCKETUNI_CABI_LIB", "").strip()
        if not lib_path:
            self.skipTest("未设置 POCKETUNI_CABI_LIB")

        lib = ctypes.CDLL(lib_path)
        lib.pocketuni_abi_version.restype = ctypes.c_uint32
        lib.pocketuni_abi_version.argtypes = []

        lib.pocketuni_runtime_new.restype = ctypes.c_uint64
        lib.pocketuni_runtime_new.argtypes = [
            ctypes.c_char_p,
            ctypes.c_size_t,
            ctypes.POINTER(ctypes.c_void_p),
            ctypes.POINTER(ctypes.c_size_t),
        ]

        lib.pocketuni_runtime_free.restype = None
        lib.pocketuni_runtime_free.argtypes = [ctypes.c_uint64]

        lib.pocketuni_invoke.restype = ctypes.c_int32
        lib.pocketuni_invoke.argtypes = [
            ctypes.c_uint64,
            ctypes.c_char_p,
            ctypes.c_size_t,
            ctypes.POINTER(ctypes.c_void_p),
            ctypes.POINTER(ctypes.c_size_t),
        ]

        lib.pocketuni_cancel.restype = ctypes.c_int32
        lib.pocketuni_cancel.argtypes = [ctypes.c_uint64, ctypes.c_char_p, ctypes.c_size_t]

        lib.pocketuni_bytes_free.restype = None
        lib.pocketuni_bytes_free.argtypes = [ctypes.c_void_p]

        self.assertEqual(lib.pocketuni_abi_version(), 1)

        cfg = json.dumps({"base_url": self.base_url, "device": "cabi"}).encode("utf-8")
        err_ptr = ctypes.c_void_p()
        err_len = ctypes.c_size_t()
        handle = lib.pocketuni_runtime_new(cfg, len(cfg), ctypes.byref(err_ptr), ctypes.byref(err_len))
        if err_ptr.value:
            lib.pocketuni_bytes_free(err_ptr)
        self.assertNotEqual(handle, 0)

        def invoke(method: str, payload: dict | None = None) -> dict:
            req = {"api_version": "v1", "call_id": "c1", "method": method}
            if payload is not None:
                req["payload"] = payload
            raw = json.dumps(req, ensure_ascii=False).encode("utf-8")
            out_ptr = ctypes.c_void_p()
            out_len = ctypes.c_size_t()
            rc = lib.pocketuni_invoke(handle, raw, len(raw), ctypes.byref(out_ptr), ctypes.byref(out_len))
            self.assertEqual(rc, 0)
            self.assertTrue(out_ptr.value)
            try:
                data = ctypes.string_at(out_ptr.value, out_len.value)
            finally:
                lib.pocketuni_bytes_free(out_ptr)
            return json.loads(data.decode("utf-8"))

        try:
            tc = self.x_sign["validCases"][0]
            res = invoke(
                "sign.generate",
                {
                    "key_hex": tc["keyHex"],
                    "iv_hex": tc["ivHex"],
                    "echo": tc["echo"],
                    "timestamp": int(tc["timestamp"]),
                    "client": tc["client"],
                },
            )
            self.assertTrue(res["ok"])
            self.assertEqual(res["data"]["sign"], tc["expectedBase64"])

            schools = invoke("school.list")
            self.assertTrue(schools["ok"])
            self.assertEqual(schools["data"]["list"][0]["short"], "HHCS")

            cid = b"non-existent"
            self.assertEqual(lib.pocketuni_cancel(handle, cid, len(cid)), 0)
        finally:
            lib.pocketuni_runtime_free(handle)


if __name__ == "__main__":
    unittest.main(verbosity=2)
