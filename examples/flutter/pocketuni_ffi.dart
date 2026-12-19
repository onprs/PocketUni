// Flutter / Dart 通过 dart:ffi 绑定 libpocketuni C-ABI 原生库的参考封装。
//
// 实际移动端应用中，应将 invoke() 放入独立 Isolate（如 Isolate.run）执行，
// 避免阻塞 UI 主线程；页面关闭或用户取消时可在任意线程调用 cancel(callId)。

import 'dart:convert';
import 'dart:ffi';
import 'dart:io';

import 'package:ffi/ffi.dart';

typedef _AbiVersionC = Uint32 Function();
typedef _AbiVersionDart = int Function();

typedef _RuntimeNewC = Uint64 Function(
  Pointer<Utf8> cfg,
  Size cfgLen,
  Pointer<Pointer<Utf8>> errOut,
  Pointer<Size> errLen,
);
typedef _RuntimeNewDart = int Function(
  Pointer<Utf8> cfg,
  int cfgLen,
  Pointer<Pointer<Utf8>> errOut,
  Pointer<Size> errLen,
);

typedef _RuntimeFreeC = Void Function(Uint64 handle);
typedef _RuntimeFreeDart = void Function(int handle);

typedef _InvokeC = Int32 Function(
  Uint64 handle,
  Pointer<Utf8> req,
  Size reqLen,
  Pointer<Pointer<Utf8>> respOut,
  Pointer<Size> respLen,
);
typedef _InvokeDart = int Function(
  int handle,
  Pointer<Utf8> req,
  int reqLen,
  Pointer<Pointer<Utf8>> respOut,
  Pointer<Size> respLen,
);

typedef _CancelC = Int32 Function(
  Uint64 handle,
  Pointer<Utf8> callId,
  Size callIdLen,
);
typedef _CancelDart = int Function(
  int handle,
  Pointer<Utf8> callId,
  int callIdLen,
);

typedef _BytesFreeC = Void Function(Pointer<Utf8> ptr);
typedef _BytesFreeDart = void Function(Pointer<Utf8> ptr);

class PocketUniNativeBridge {
  late final DynamicLibrary _lib;
  late final _AbiVersionDart _abiVersion;
  late final _RuntimeNewDart _runtimeNew;
  late final _RuntimeFreeDart _runtimeFree;
  late final _InvokeDart _invoke;
  late final _CancelDart _cancel;
  late final _BytesFreeDart _bytesFree;
  int _handle = 0;

  PocketUniNativeBridge({DynamicLibrary? library, Map<String, dynamic>? config}) {
    _lib = library ?? _openDefaultLibrary();
    _abiVersion = _lib.lookupFunction<_AbiVersionC, _AbiVersionDart>('pocketuni_abi_version');
    _runtimeNew = _lib.lookupFunction<_RuntimeNewC, _RuntimeNewDart>('pocketuni_runtime_new');
    _runtimeFree = _lib.lookupFunction<_RuntimeFreeC, _RuntimeFreeDart>('pocketuni_runtime_free');
    _invoke = _lib.lookupFunction<_InvokeC, _InvokeDart>('pocketuni_invoke');
    _cancel = _lib.lookupFunction<_CancelC, _CancelDart>('pocketuni_cancel');
    _bytesFree = _lib.lookupFunction<_BytesFreeC, _BytesFreeDart>('pocketuni_bytes_free');

    final cfgJson = jsonEncode(config ?? {'device': Platform.isIOS ? 'ios' : 'android'});
    final cfgBytes = utf8.encode(cfgJson);
    final cfgPtr = cfgJson.toNativeUtf8();
    final errOut = calloc<Pointer<Utf8>>();
    final errLen = calloc<Size>();
    try {
      _handle = _runtimeNew(cfgPtr, cfgBytes.length, errOut, errLen);
      if (_handle == 0) {
        String msg = 'unknown error';
        if (errOut.value != nullptr) {
          try {
            msg = errOut.value.toDartString(length: errLen.value);
          } finally {
            _bytesFree(errOut.value);
          }
        }
        throw StateError('pocketuni_runtime_new failed: $msg');
      }
    } finally {
      calloc.free(cfgPtr);
      calloc.free(errOut);
      calloc.free(errLen);
    }
  }

  static DynamicLibrary _openDefaultLibrary() {
    if (Platform.isIOS) {
      return DynamicLibrary.process();
    }
    if (Platform.isMacOS) {
      return DynamicLibrary.open('libpocketuni.dylib');
    }
    if (Platform.isWindows) {
      return DynamicLibrary.open('libpocketuni.dll');
    }
    return DynamicLibrary.open('libpocketuni.so');
  }

  int get abiVersion => _abiVersion();

  Map<String, dynamic> invoke(
    String method, {
    Map<String, dynamic>? payload,
    String? callId,
  }) {
    if (_handle == 0) {
      throw StateError('PocketUniNativeBridge is already closed');
    }
    final reqJson = jsonEncode({
      'api_version': 'v1',
      if (callId != null && callId.isNotEmpty) 'call_id': callId,
      'method': method,
      if (payload != null) 'payload': payload,
    });
    final reqBytes = utf8.encode(reqJson);
    final reqPtr = reqJson.toNativeUtf8();
    final respOut = calloc<Pointer<Utf8>>();
    final respLen = calloc<Size>();
    try {
      final rc = _invoke(_handle, reqPtr, reqBytes.length, respOut, respLen);
      if (rc != 0 || respOut.value == nullptr) {
        throw StateError('pocketuni_invoke failed with rc=$rc');
      }
      final String raw;
      try {
        raw = respOut.value.toDartString(length: respLen.value);
      } finally {
        _bytesFree(respOut.value);
      }
      return jsonDecode(raw) as Map<String, dynamic>;
    } finally {
      calloc.free(reqPtr);
      calloc.free(respOut);
      calloc.free(respLen);
    }
  }

  bool cancel(String callId) {
    if (_handle == 0 || callId.isEmpty) return false;
    final bytes = utf8.encode(callId);
    final ptr = callId.toNativeUtf8();
    try {
      return _cancel(_handle, ptr, bytes.length) == 1;
    } finally {
      calloc.free(ptr);
    }
  }

  void close() {
    if (_handle != 0) {
      _runtimeFree(_handle);
      _handle = 0;
    }
  }
}
