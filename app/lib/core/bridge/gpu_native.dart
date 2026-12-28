import 'dart:ffi';
import 'dart:io';
import 'dart:typed_data';

import 'package:ffi/ffi.dart';
import 'package:flutter/services.dart';

/// Mirrors `KzGpuStats` in `native/kizunagpu/include/kizunagpu.h`.
/// Field offsets: 0, 4, 8, 12, 16, 24, 28 (32 bytes, naturally aligned).
final class KzGpuStatsStruct extends Struct {
  @Uint32()
  external int epoch;
  @Uint32()
  external int ready;
  @Uint32()
  external int framesRendered;
  @Uint32()
  external int texturesResident;
  @Uint64()
  external int textureBytes;
  @Uint32()
  external int lastFrameUs;
  @Uint32()
  external int glErrors;
}

typedef GpuStatsSnapshot = ({
  int epoch,
  bool ready,
  int framesRendered,
  int texturesResident,
  int textureBytes,
  int lastFrameUs,
  int glErrors,
});

typedef GpuSurfaceHandle = ({
  int textureId,
  int nativeHandle,
  int epoch,
});

typedef _KzGpuGetEpochC = Uint32 Function(Pointer<Void>);
typedef _KzGpuGetEpochDart = int Function(Pointer<Void>);
typedef _KzGpuIsReadyC = Int32 Function(Pointer<Void>);
typedef _KzGpuIsReadyDart = int Function(Pointer<Void>);
typedef _KzGpuAllocUploadC = Pointer<Void> Function(Uint32);
typedef _KzGpuAllocUploadDart = Pointer<Void> Function(int);
typedef _KzGpuFreeUploadC = Void Function(Pointer<Void>);
typedef _KzGpuFreeUploadDart = void Function(Pointer<Void>);
typedef _KzGpuCommitUploadC = Int32 Function(
    Pointer<Void>, Uint32, Uint32, Uint32, Uint32, Pointer<Void>, Uint32);
typedef _KzGpuCommitUploadDart = int Function(
    Pointer<Void>, int, int, int, int, Pointer<Void>, int);
typedef _KzGpuEvictTexturesC = Int32 Function(
    Pointer<Void>, Pointer<Uint32>, Uint32);
typedef _KzGpuEvictTexturesDart = int Function(
    Pointer<Void>, Pointer<Uint32>, int);
typedef _KzGpuSubmitFrameC = Int32 Function(
    Pointer<Void>, Pointer<Uint8>, Uint32);
typedef _KzGpuSubmitFrameDart = int Function(
    Pointer<Void>, Pointer<Uint8>, int);
typedef _KzGpuGetStatsC = Void Function(
    Pointer<Void>, Pointer<KzGpuStatsStruct>);
typedef _KzGpuGetStatsDart = void Function(
    Pointer<Void>, Pointer<KzGpuStatsStruct>);

/// Direct `dart:ffi` bindings to `libkizunagpu.so` (Android OpenGL ES 3.0 compositor).
class NativeGpuBindings {
  final DynamicLibrary library;

  late final _KzGpuGetEpochDart _getEpoch = library
      .lookupFunction<_KzGpuGetEpochC, _KzGpuGetEpochDart>('kz_gpu_get_epoch');
  late final _KzGpuIsReadyDart _isReady = library
      .lookupFunction<_KzGpuIsReadyC, _KzGpuIsReadyDart>('kz_gpu_is_ready');
  late final _KzGpuAllocUploadDart _allocUpload =
      library.lookupFunction<_KzGpuAllocUploadC, _KzGpuAllocUploadDart>(
          'kz_gpu_alloc_upload');
  late final _KzGpuFreeUploadDart _freeUpload =
      library.lookupFunction<_KzGpuFreeUploadC, _KzGpuFreeUploadDart>(
          'kz_gpu_free_upload');
  late final _KzGpuCommitUploadDart _commitUpload =
      library.lookupFunction<_KzGpuCommitUploadC, _KzGpuCommitUploadDart>(
          'kz_gpu_commit_upload');
  late final _KzGpuEvictTexturesDart _evictTextures =
      library.lookupFunction<_KzGpuEvictTexturesC, _KzGpuEvictTexturesDart>(
          'kz_gpu_evict_textures');
  late final _KzGpuSubmitFrameDart _submitFrame =
      library.lookupFunction<_KzGpuSubmitFrameC, _KzGpuSubmitFrameDart>(
          'kz_gpu_submit_frame');
  late final _KzGpuGetStatsDart _getStats = library
      .lookupFunction<_KzGpuGetStatsC, _KzGpuGetStatsDart>('kz_gpu_get_stats');

  NativeGpuBindings(this.library);

  /// Opens `libkizunagpu.so` on Android; returns `null` on unsupported platforms
  /// so callers gracefully fall back to the CPU Compose() path.
  static NativeGpuBindings? tryOpen() {
    if (!Platform.isAndroid) {
      return null;
    }
    try {
      final lib = DynamicLibrary.open('libkizunagpu.so');
      if (!lib.providesSymbol('kz_gpu_submit_frame')) {
        return null;
      }
      return NativeGpuBindings(lib);
    } catch (_) {
      return null;
    }
  }

  int getEpoch(int nativeHandle) {
    if (nativeHandle == 0) return 0;
    return _getEpoch(Pointer<Void>.fromAddress(nativeHandle));
  }

  bool isReady(int nativeHandle) {
    if (nativeHandle == 0) return false;
    return _isReady(Pointer<Void>.fromAddress(nativeHandle)) != 0;
  }

  Pointer<Void> allocUpload(int byteLen) => _allocUpload(byteLen);

  void freeUpload(Pointer<Void> ptr) {
    if (ptr != nullptr) {
      _freeUpload(ptr);
    }
  }

  bool commitUpload({
    required int nativeHandle,
    required int texId,
    required int width,
    required int height,
    required int format,
    required Pointer<Void> data,
    required int byteLen,
  }) {
    if (nativeHandle == 0 || data == nullptr) {
      if (data != nullptr) {
        _freeUpload(data);
      }
      return false;
    }
    return _commitUpload(
          Pointer<Void>.fromAddress(nativeHandle),
          texId,
          width,
          height,
          format,
          data,
          byteLen,
        ) !=
        0;
  }

  /// Convenience helper for Dart-generated textures (e.g. smoke tests): copies
  /// [bytes] directly into C++ staging memory and transfers ownership to GL thread.
  bool uploadBytes({
    required int nativeHandle,
    required int texId,
    required int width,
    required int height,
    required int format,
    required Uint8List bytes,
  }) {
    if (nativeHandle == 0 || bytes.isEmpty) return false;
    final ptr = allocUpload(bytes.length);
    if (ptr == nullptr) return false;
    ptr.cast<Uint8>().asTypedList(bytes.length).setAll(0, bytes);
    return commitUpload(
      nativeHandle: nativeHandle,
      texId: texId,
      width: width,
      height: height,
      format: format,
      data: ptr,
      byteLen: bytes.length,
    );
  }

  bool evictTextures(int nativeHandle, List<int> ids) {
    if (nativeHandle == 0 || ids.isEmpty) return true;
    final ptr = calloc<Uint32>(ids.length);
    try {
      for (var i = 0; i < ids.length; i++) {
        ptr[i] = ids[i];
      }
      return _evictTextures(
            Pointer<Void>.fromAddress(nativeHandle),
            ptr,
            ids.length,
          ) !=
          0;
    } finally {
      calloc.free(ptr);
    }
  }

  bool submitFrame(int nativeHandle, Uint8List dlBytes) {
    if (nativeHandle == 0 || dlBytes.length < 24) return false;
    final ptr = calloc<Uint8>(dlBytes.length);
    try {
      ptr.asTypedList(dlBytes.length).setAll(0, dlBytes);
      return _submitFrame(
            Pointer<Void>.fromAddress(nativeHandle),
            ptr,
            dlBytes.length,
          ) !=
          0;
    } finally {
      calloc.free(ptr);
    }
  }

  GpuStatsSnapshot getStats(int nativeHandle) {
    final out = calloc<KzGpuStatsStruct>();
    try {
      _getStats(Pointer<Void>.fromAddress(nativeHandle), out);
      final s = out.ref;
      return (
        epoch: s.epoch,
        ready: s.ready != 0,
        framesRendered: s.framesRendered,
        texturesResident: s.texturesResident,
        textureBytes: s.textureBytes,
        lastFrameUs: s.lastFrameUs,
        glErrors: s.glErrors,
      );
    } finally {
      calloc.free(out);
    }
  }
}

/// Platform channel wrapper for `GpuSurfaceBridge.kt` (`TextureRegistry.SurfaceProducer`).
class GpuSurfaceChannel {
  static const MethodChannel _channel = MethodChannel('kizuna/gpu_surface');

  static Future<bool> isAvailable() async {
    if (!Platform.isAndroid) return false;
    try {
      final ok = await _channel.invokeMethod<bool>('isAvailable');
      return ok ?? false;
    } catch (_) {
      return false;
    }
  }

  static Future<GpuSurfaceHandle?> createSurface({
    required int width,
    required int height,
  }) async {
    if (!Platform.isAndroid) return null;
    try {
      final raw = await _channel.invokeMapMethod<String, dynamic>(
        'createSurface',
        <String, dynamic>{'width': width, 'height': height},
      );
      if (raw == null) return null;
      final texId = (raw['textureId'] as num?)?.toInt() ?? -1;
      final handle = (raw['nativeHandle'] as num?)?.toInt() ?? 0;
      final epoch = (raw['epoch'] as num?)?.toInt() ?? 0;
      if (texId < 0 || handle == 0) return null;
      return (textureId: texId, nativeHandle: handle, epoch: epoch);
    } catch (_) {
      return null;
    }
  }

  static Future<void> resizeSurface({
    required int textureId,
    required int width,
    required int height,
  }) async {
    if (!Platform.isAndroid || textureId < 0) return;
    try {
      await _channel.invokeMethod<void>('resizeSurface', <String, dynamic>{
        'textureId': textureId,
        'width': width,
        'height': height,
      });
    } catch (_) {
    }
  }

  static Future<void> disposeSurface(int textureId) async {
    if (!Platform.isAndroid || textureId < 0) return;
    try {
      await _channel.invokeMethod<void>('disposeSurface', <String, dynamic>{
        'textureId': textureId,
      });
    } catch (_) {
    }
  }
}

/// Minimal KZDL v1 binary Display List builder in Dart matching `enginego/core/gpu.go`
/// byte-for-byte. Used for standalone GPU smoke verification in Phase 3.
class KzdlBuilder {
  static const int fmtRgba8 = 0;
  static const int fmtR8 = 1;

  static const int blendNormal = 0;
  static const int blendAdd = 1;
  static const int blendMultiply = 2;
  static const int blendCopy = 3;

  static const int passStage = 0;
  static const int passTransPrev = 1;
  static const int passScreen = 2;
  static const int passScratchA = 3;
  static const int passScratchB = 4;

  static const int transFade = 1;
  static const int transBitmapFade = 2;
  static const int transBlur3 = 40;
  static const int transZoom3 = 53;
  static const int transZyami = 54;

  static const int quadFlagSourcePass = 1 << 0;
  static const int motionBlurFlagReset = 1 << 0;
  static const int motionBlurFlagActive = 1 << 1;
  static const int overlayFlagNoise = 1 << 0;

  final BytesBuilder _buf = BytesBuilder(copy: true);
  final ByteData _scratch = ByteData(8);
  late final Uint8List _scratch2 = Uint8List.view(_scratch.buffer, 0, 2);
  late final Uint8List _scratch4 = Uint8List.view(_scratch.buffer, 0, 4);
  int _cmdCount = 0;

  void begin(int canvasWidth, int canvasHeight, {int flags = 0}) {
    _buf.clear();
    _cmdCount = 0;
    _buf.add(const <int>[0x4B, 0x5A, 0x44, 0x4C]); // "KZDL"
    _u16(1); // version
    _u16(flags);
    _u32(canvasWidth);
    _u32(canvasHeight);
    _u32(0); // cmdCount patched in finish()
    _u32(0); // reserved
  }

  void _u16(int v) {
    _scratch.setUint16(0, v, Endian.little);
    _buf.add(_scratch2);
  }

  void _u32(int v) {
    _scratch.setUint32(0, v, Endian.little);
    _buf.add(_scratch4);
  }

  void _f32(double v) {
    _scratch.setFloat32(0, v, Endian.little);
    _buf.add(_scratch4);
  }

  void _cmdHeader(int op, int flags, int payloadBytes) {
    _u16(op);
    _u16(flags);
    _u32(payloadBytes);
    _cmdCount++;
  }

  void clear(double r, double g, double b, double a) {
    _cmdHeader(1, 0, 16);
    _f32(r);
    _f32(g);
    _f32(b);
    _f32(a);
  }

  void beginPass(int target) {
    _cmdHeader(2, 0, 8);
    _u32(target);
    _u32(0);
  }

  void endPass() {
    _cmdHeader(3, 0, 0);
  }

  void copyPass(int srcTarget, int dstTarget) {
    _cmdHeader(4, 0, 8);
    _u32(srcTarget);
    _u32(dstTarget);
  }

  void drawQuad({
    int flags = 0,
    required int texId,
    int blendMode = blendNormal,
    double srcU0 = 0.0,
    double srcV0 = 0.0,
    double srcU1 = 1.0,
    double srcV1 = 1.0,
    required double dstX,
    required double dstY,
    required double dstW,
    required double dstH,
    double? pivotX,
    double? pivotY,
    double scaleX = 1.0,
    double scaleY = 1.0,
    double rotRad = 0.0,
    double alpha = 1.0,
    int tintRgba = 0xFFFFFFFF,
  }) {
    _cmdHeader(5, flags, 68);
    _u32(texId);
    _u32(blendMode);
    _f32(srcU0);
    _f32(srcV0);
    _f32(srcU1);
    _f32(srcV1);
    _f32(dstX);
    _f32(dstY);
    _f32(dstW);
    _f32(dstH);
    _f32(pivotX ?? dstW * 0.5);
    _f32(pivotY ?? dstH * 0.5);
    _f32(scaleX);
    _f32(scaleY);
    _f32(rotRad);
    _f32(alpha);
    _u32(tintRgba);
  }

  void blurPass({
    required int srcTarget,
    required int dstTarget,
    required double radius,
    double sigma = 0.0,
  }) {
    _cmdHeader(6, 0, 16);
    _u32(srcTarget);
    _u32(dstTarget);
    _f32(radius);
    _f32(sigma);
  }

  void transition({
    required int type,
    required int prevTarget,
    required int curTarget,
    required int dstTarget,
    int maskTexId = 0,
    required double progress,
    double param0 = 0.0,
    double param1 = 0.0,
  }) {
    _cmdHeader(7, 0, 36);
    _u32(type);
    _u32(prevTarget);
    _u32(curTarget);
    _u32(dstTarget);
    _u32(maskTexId);
    _f32(progress);
    _f32(param0);
    _f32(param1);
    _u32(0);
  }

  void motionBlur({
    required int flags,
    required int srcTarget,
    required int dstTarget,
    required double persistence,
    int passes = 1,
    double passAlpha = 0.0,
  }) {
    _cmdHeader(8, flags, 20);
    _u32(srcTarget);
    _u32(dstTarget);
    _f32(persistence);
    _u32(passes);
    _f32(passAlpha);
  }

  void solidOverlay({
    int flags = 0,
    int blendMode = blendNormal,
    required double dstX,
    required double dstY,
    required double dstW,
    required double dstH,
    required double r,
    required double g,
    required double b,
    required double a,
    double noiseStrength = 0.0,
    double seed = 0.0,
  }) {
    _cmdHeader(9, flags, 44);
    _u32(blendMode);
    _f32(dstX);
    _f32(dstY);
    _f32(dstW);
    _f32(dstH);
    _f32(r);
    _f32(g);
    _f32(b);
    _f32(a);
    _f32(noiseStrength);
    _f32(seed);
  }

  Uint8List finish() {
    final bytes = _buf.takeBytes();
    final bd = ByteData.sublistView(bytes);
    bd.setUint32(16, _cmdCount, Endian.little);
    return bytes;
  }
}
