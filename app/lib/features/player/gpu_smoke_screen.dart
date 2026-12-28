import 'dart:async';
import 'dart:math' as math;
import 'dart:typed_data';

import 'package:flutter/material.dart';
import 'package:flutter/scheduler.dart';

import '../../core/bridge/gpu_native.dart';
import 'frame_channel.dart';
import 'frame_painter.dart';

/// Phase 3 standalone OpenGL ES 3.0 smoke verification screen.
///
/// Exercises the full production GPU bridge without touching `nekosdk`:
///   1. Android `TextureRegistry.SurfaceProducer` (`GpuSurfaceBridge.kt`)
///   2. `libkizunagpu.so` GL thread + FFI texture upload + KZDL v1 submission
///   3. `FrameSourceView` (`Texture(textureId)` underneath + transparent `FramePainter` `TextRun[]` on top)
///   4. Color/orientation calibration (TL=RED, TR=GREEN, BL=BLUE, BR=YELLOW),
///      bilinear rotating/scaling emblem, BlurPass halo, 3-pass MotionBlur trail,
///      and periodic Zoom3 / BitmapFade transitions.
///   5. Automatic texture re-upload whenever `gpuEpoch` increments across
///      background/resume surface recreations.
class GpuSmokeScreen extends StatefulWidget {
  const GpuSmokeScreen({super.key});

  @override
  State<GpuSmokeScreen> createState() => _GpuSmokeScreenState();
}

class _GpuSmokeScreenState extends State<GpuSmokeScreen>
    with SingleTickerProviderStateMixin {
  static const int _canvasW = 1280;
  static const int _canvasH = 720;

  final FrameBus _frameBus = FrameBus();
  final KzdlBuilder _dl = KzdlBuilder();

  NativeGpuBindings? _gpu;
  GpuSurfaceHandle? _surface;
  Ticker? _ticker;
  String? _error;

  late final Uint8List _bgTex;
  late final Uint8List _emblemTex;
  late final Uint8List _maskTex;

  int _uploadedEpoch = 0;
  int _frameIndex = 0;
  int _lastStatsLogMs = 0;
  int _fpsWindowFrames = 0;
  int _fpsWindowStartMs = 0;
  double _measuredFps = 0;
  GpuStatsSnapshot? _lastStats;

  @override
  void initState() {
    super.initState();
    _bgTex = _buildCalibrationBackground(_canvasW, _canvasH);
    _emblemTex = _buildEmblemTexture(256, 256);
    _maskTex = _buildRadialRuleMask(256, 256);
    unawaited(_initGpu());
  }

  Future<void> _initGpu() async {
    final gpu = NativeGpuBindings.tryOpen();
    if (gpu == null) {
      if (mounted) {
        setState(() {
          _error = 'libkizunagpu.so unavailable on this platform';
        });
      }
      return;
    }
    final surface = await GpuSurfaceChannel.createSurface(
      width: _canvasW,
      height: _canvasH,
    );
    if (!mounted) {
      if (surface != null) {
        await GpuSurfaceChannel.disposeSurface(surface.textureId);
      }
      return;
    }
    if (surface == null) {
      setState(() {
        _error = 'GpuSurfaceChannel.createSurface failed';
      });
      return;
    }

    _gpu = gpu;
    _surface = surface;
    _frameBus.attachGpuSurface(
      textureId: surface.textureId,
      canvasWidth: _canvasW,
      canvasHeight: _canvasH,
    );

    final nowMs = DateTime.now().millisecondsSinceEpoch;
    _fpsWindowStartMs = nowMs;
    _lastStatsLogMs = nowMs;
    _ticker = createTicker(_onTick)..start();
    if (mounted) {
      setState(() {});
    }
  }

  void _uploadAllTextures(NativeGpuBindings gpu, int handle) {
    gpu.uploadBytes(
      nativeHandle: handle,
      texId: 1,
      width: _canvasW,
      height: _canvasH,
      format: KzdlBuilder.fmtRgba8,
      bytes: _bgTex,
    );
    gpu.uploadBytes(
      nativeHandle: handle,
      texId: 2,
      width: 256,
      height: 256,
      format: KzdlBuilder.fmtRgba8,
      bytes: _emblemTex,
    );
    gpu.uploadBytes(
      nativeHandle: handle,
      texId: 3,
      width: 256,
      height: 256,
      format: KzdlBuilder.fmtR8,
      bytes: _maskTex,
    );
  }

  void _onTick(Duration elapsed) {
    final gpu = _gpu;
    final surface = _surface;
    if (gpu == null || surface == null) return;

    final epoch = gpu.getEpoch(surface.nativeHandle);
    if (epoch == 0) {
      // Surface currently detached (e.g. app in background); skip until onSurfaceAvailable.
      return;
    }

    var resetMotionBlur = false;
    if (epoch != _uploadedEpoch) {
      _uploadAllTextures(gpu, surface.nativeHandle);
      _uploadedEpoch = epoch;
      resetMotionBlur = true;
      debugPrint('KizunaGpuSmoke: uploaded textures for epoch=$epoch');
    }

    final t = elapsed.inMicroseconds / 1000000.0;
    _frameIndex++;

    // Build a full pipeline KZDL frame exercising all 5 frozen GPU primitives:
    // 1. ScratchA: draw orbiting emblem + Gaussian BlurPass halo
    // 2. Stage: calibration background + blurred halo + crisp bilinear rotating/scaling emblem
    // 3. Periodic Zoom3 (op=9 type=53) / BitmapFade (type=2) pulse every 6 seconds
    // 4. Persistent ping-pong MotionBlur (k=0.7754, matching rinjin param=200)
    // 5. Subtle SolidOverlay border flash on cycle boundary
    final orbitX = 640.0 + math.cos(t * 2.1) * 320.0;
    final orbitY = 360.0 + math.sin(t * 2.9) * 165.0;
    final scale = 1.0 + 0.35 * math.sin(t * 1.7);
    final rot = t * 1.4;

    _dl.begin(
      _canvasW,
      _canvasH,
      flags: resetMotionBlur ? 1 : 0,
    );

    // ScratchA: emblem copy + 10px Gaussian blur for glowing halo.
    _dl.beginPass(KzdlBuilder.passScratchA);
    _dl.clear(0, 0, 0, 0);
    _dl.drawQuad(
      texId: 2,
      blendMode: KzdlBuilder.blendCopy,
      dstX: orbitX - 128.0,
      dstY: orbitY - 128.0,
      dstW: 256.0,
      dstH: 256.0,
      scaleX: scale * 1.15,
      scaleY: scale * 1.15,
      rotRad: rot,
      alpha: 0.75,
    );
    _dl.blurPass(
      srcTarget: KzdlBuilder.passScratchA,
      dstTarget: KzdlBuilder.passScratchA,
      radius: 10.0,
    );
    _dl.endPass();

    // Stage: calibration background + blurred halo + main rotating emblem.
    _dl.beginPass(KzdlBuilder.passStage);
    _dl.clear(0, 0, 0, 1);
    _dl.drawQuad(
      texId: 1,
      blendMode: KzdlBuilder.blendCopy,
      dstX: 0,
      dstY: 0,
      dstW: _canvasW.toDouble(),
      dstH: _canvasH.toDouble(),
    );
    _dl.drawQuad(
      flags: KzdlBuilder.quadFlagSourcePass,
      texId: KzdlBuilder.passScratchA,
      blendMode: KzdlBuilder.blendAdd,
      dstX: 0,
      dstY: 0,
      dstW: _canvasW.toDouble(),
      dstH: _canvasH.toDouble(),
      alpha: 0.65,
    );
    _dl.drawQuad(
      texId: 2,
      blendMode: KzdlBuilder.blendNormal,
      dstX: orbitX - 128.0,
      dstY: orbitY - 128.0,
      dstW: 256.0,
      dstH: 256.0,
      scaleX: scale,
      scaleY: scale,
      rotRad: rot,
    );
    _dl.endPass();

    // Every 6s, run a 1.0s Zoom3 (type=53) or BitmapFade (type=2) pulse into Stage.
    final cycle = t % 6.0;
    if (cycle < 1.0 && _frameIndex > 2) {
      final useZoom3 = ((t ~/ 6.0) % 2) == 0;
      _dl.copyPass(KzdlBuilder.passStage, KzdlBuilder.passTransPrev);
      _dl.transition(
        type: useZoom3 ? KzdlBuilder.transZoom3 : KzdlBuilder.transBitmapFade,
        prevTarget: KzdlBuilder.passTransPrev,
        curTarget: KzdlBuilder.passStage,
        dstTarget: KzdlBuilder.passStage,
        maskTexId: 3,
        progress: cycle,
        param0: useZoom3 ? 0.5 : 0.15,
      );
    }

    // MotionBlur -> Screen (persistence = 0.7754 matching rinjin param=200).
    _dl.motionBlur(
      flags: KzdlBuilder.motionBlurFlagActive |
          (resetMotionBlur ? KzdlBuilder.motionBlurFlagReset : 0),
      srcTarget: KzdlBuilder.passStage,
      dstTarget: KzdlBuilder.passScreen,
      persistence: 0.7754,
    );

    // Subtle white pulse overlay on frame 1 of each epoch for visual confirmation.
    if (resetMotionBlur) {
      _dl.solidOverlay(
        blendMode: KzdlBuilder.blendNormal,
        dstX: 0,
        dstY: 0,
        dstW: _canvasW.toDouble(),
        dstH: _canvasH.toDouble(),
        r: 1,
        g: 1,
        b: 1,
        a: 0.15,
      );
    }

    gpu.submitFrame(surface.nativeHandle, _dl.finish());

    _fpsWindowFrames++;
    final nowMs = DateTime.now().millisecondsSinceEpoch;
    final dtMs = nowMs - _fpsWindowStartMs;
    if (dtMs >= 500) {
      _measuredFps = (_fpsWindowFrames * 1000.0) / dtMs;
      _fpsWindowFrames = 0;
      _fpsWindowStartMs = nowMs;
      final stats = gpu.getStats(surface.nativeHandle);
      _lastStats = stats;

      // Update transparent FramePainter TextRuns (only twice/sec -> zero 60fps UI churn).
      _frameBus.publishGpuRuns(<TextRun>[
        const TextRun(
          text: 'TL: RED (#FF0000)  |  GPU GLES 3.0 校准',
          x: 24,
          y: 52,
          size: 28,
          color: 0xFFFFFFFF,
          outline: 0xFF000000,
          shadow: 2,
          bold: true,
        ),
        TextRun(
          text:
              'FPS: ${_measuredFps.toStringAsFixed(1)}  |  epoch=${stats.epoch}  frames=${stats.framesRendered}  gpu=${stats.lastFrameUs}us  tex=${stats.texturesResident} (${(stats.textureBytes / 1024 / 1024).toStringAsFixed(1)}MB)  glErr=${stats.glErrors}',
          x: 24,
          y: 690,
          size: 24,
          color: 0xFFFFFFFF,
          outline: 0xFF000000,
          shadow: 2,
        ),
      ]);

      if (nowMs - _lastStatsLogMs >= 1000) {
        _lastStatsLogMs = nowMs;
        debugPrint(
          'KizunaGpuSmoke: fps=${_measuredFps.toStringAsFixed(1)} '
          'epoch=${stats.epoch} frames=${stats.framesRendered} '
          'lastUs=${stats.lastFrameUs} tex=${stats.texturesResident} '
          'glErr=${stats.glErrors}',
        );
      }
      if (mounted) {
        setState(() {});
      }
    }
  }

  @override
  void dispose() {
    _ticker?.stop();
    _ticker?.dispose();
    _ticker = null;
    final surface = _surface;
    _surface = null;
    _frameBus.detachGpuSurface();
    _frameBus.dispose();
    if (surface != null) {
      unawaited(GpuSurfaceChannel.disposeSurface(surface.textureId));
    }
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final stats = _lastStats;
    return Scaffold(
      backgroundColor: Colors.black,
      body: SafeArea(
        child: Stack(
          children: <Widget>[
            Center(
              child: AspectRatio(
                aspectRatio: _canvasW / _canvasH,
                child: _error != null
                    ? Center(
                        child: Text(
                          _error!,
                          style: const TextStyle(color: Colors.redAccent),
                        ),
                      )
                    : FrameSourceView(bus: _frameBus),
              ),
            ),
            Positioned(
              top: 8,
              right: 8,
              child: Row(
                mainAxisSize: MainAxisSize.min,
                children: <Widget>[
                  if (stats != null)
                    Container(
                      padding: const EdgeInsets.symmetric(
                          horizontal: 10, vertical: 6),
                      decoration: BoxDecoration(
                        color: Colors.black54,
                        borderRadius: BorderRadius.circular(8),
                      ),
                      child: Text(
                        '${_measuredFps.toStringAsFixed(1)} FPS | ep=${stats.epoch} | ${stats.lastFrameUs}us | err=${stats.glErrors}',
                        style: const TextStyle(
                          color: Colors.white,
                          fontSize: 12,
                          fontFamily: 'monospace',
                        ),
                      ),
                    ),
                  const SizedBox(width: 8),
                  IconButton(
                    icon: const Icon(Icons.close, color: Colors.white),
                    style: IconButton.styleFrom(backgroundColor: Colors.black54),
                    onPressed: () => Navigator.of(context).maybePop(),
                  ),
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }

  /// Generates a 1280x720 RGBA8 calibration image:
  ///   - Top-Left     (0..320,    0..180): Pure Red    (255, 0,   0, 255)
  ///   - Top-Right    (960..1280, 0..180): Pure Green  (0, 255,   0, 255)
  ///   - Bottom-Left  (0..320,  540..720): Pure Blue   (0,   0, 255, 255)
  ///   - Bottom-Right (960..1280,540..720): Pure Yellow (255, 255, 0, 255)
  ///   - Interior: smooth dark-slate gradient + anti-aliased grid.
  static Uint8List _buildCalibrationBackground(int w, int h) {
    final buf = Uint8List(w * h * 4);
    var p = 0;
    for (var y = 0; y < h; y++) {
      final topBand = y < 180;
      final bottomBand = y >= h - 180;
      for (var x = 0; x < w; x++) {
        int r, g, b;
        if (topBand && x < 320) {
          r = 255;
          g = 0;
          b = 0;
        } else if (topBand && x >= w - 320) {
          r = 0;
          g = 255;
          b = 0;
        } else if (bottomBand && x < 320) {
          r = 0;
          g = 0;
          b = 255;
        } else if (bottomBand && x >= w - 320) {
          r = 255;
          g = 255;
          b = 0;
        } else {
          final gx = (x % 64 == 0) || (y % 64 == 0);
          r = gx ? 70 : (20 + (x * 40 ~/ w));
          g = gx ? 85 : (24 + (y * 44 ~/ h));
          b = gx ? 110 : 42;
        }
        buf[p++] = r;
        buf[p++] = g;
        buf[p++] = b;
        buf[p++] = 255;
      }
    }
    return buf;
  }

  /// Generates a 256x256 RGBA8 emblem with smooth circular alpha feathering.
  static Uint8List _buildEmblemTexture(int w, int h) {
    final buf = Uint8List(w * h * 4);
    final cx = w * 0.5;
    final cy = h * 0.5;
    final maxR = w * 0.44;
    var p = 0;
    for (var y = 0; y < h; y++) {
      for (var x = 0; x < w; x++) {
        final dx = x - cx;
        final dy = y - cy;
        final dist = math.sqrt(dx * dx + dy * dy);
        final aNorm = ((maxR - dist) / 14.0).clamp(0.0, 1.0);
        final angle = math.atan2(dy, dx);
        final r = (128 + 127 * math.sin(angle * 2.0)).round().clamp(0, 255);
        final g = (128 + 127 * math.cos(angle * 3.0)).round().clamp(0, 255);
        final b = (210 - (dist / maxR * 120)).round().clamp(0, 255);
        buf[p++] = r;
        buf[p++] = g;
        buf[p++] = b;
        buf[p++] = (aNorm * 255.0).round();
      }
    }
    return buf;
  }

  /// Generates a 256x256 R8 radial rule mask for BitmapFade transition testing.
  static Uint8List _buildRadialRuleMask(int w, int h) {
    final buf = Uint8List(w * h);
    final cx = w * 0.5;
    final cy = h * 0.5;
    final maxDist = math.sqrt(cx * cx + cy * cy);
    var p = 0;
    for (var y = 0; y < h; y++) {
      for (var x = 0; x < w; x++) {
        final dx = x - cx;
        final dy = y - cy;
        final v = (math.sqrt(dx * dx + dy * dy) / maxDist * 255.0)
            .round()
            .clamp(0, 255);
        buf[p++] = v;
      }
    }
    return buf;
  }
}
