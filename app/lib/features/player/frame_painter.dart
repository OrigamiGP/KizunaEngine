import 'dart:async';
import 'dart:math' as math;
import 'dart:ui' as ui;

import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';

import 'frame_channel.dart';

/// RGBA 字节 → [ui.Image]，全在 UI isolate 上跑。
///
/// 这里有一次无法回避的拷贝：[ui.ImmutableBuffer.fromUint8List] 会把 [bytes]
/// 拷进引擎侧内存（Uint8List 走的就是这条拷贝路径，没有只借指针的 API）。
/// [ui.ImageDescriptor] 不需要 targetWidth/targetHeight —— 目标尺寸就是原尺寸，
/// 递进去只会多走一次缩放采样。
///
/// 临时对象的释放顺序：codec → descriptor → buffer（descriptor 自己持有
/// buffer 的引用，先放 buffer 会在 debug 下报"descriptor 用到了已释放的 buffer"）。
/// 返回的 image 已经解码完成，不依赖这两个对象，可以安全释放。
Future<ui.Image> decodeRgbaImage(
    Uint8List bytes, int width, int height) async {
  final buffer = await ui.ImmutableBuffer.fromUint8List(bytes);
  ui.ImageDescriptor? descriptor;
  try {
    descriptor = ui.ImageDescriptor.raw(
      buffer,
      width: width,
      height: height,
      pixelFormat: ui.PixelFormat.rgba8888,
    );
    final codec = await descriptor.instantiateCodec();
    try {
      final frame = await codec.getNextFrame();
      return frame.image;
    } finally {
      codec.dispose();
    }
  } finally {
    descriptor?.dispose();
    buffer.dispose();
  }
}

/// 排版结果缓存：一次 [TextPainter.layout] 就是一次字形整形 + 断行，日文文本
/// 尤其贵。krkr 的动画期间位图每帧都换、文字却几乎不动（对白静止、只有背景/
/// 立绘在动），不缓存就等于每帧给同样的文字重新做一次排版。
///
/// 只在 UI isolate 上访问（FramePainter.paint），所以不需要锁。键包含所有会
/// 改变排版或外观的输入：文本、字号、字重、颜色、折行宽度、描边色与线宽。
/// 颜色也计入键是刻意的——文字淡入会逐帧改 alpha，那段时间缓存会失效，但
/// 那种动画本身的时长有限，而"背景在动、文字不动"才是常态。
class _TextLayoutCache {
  // 一条对白通常只有几十个 run，128 条足以覆盖"上一句 + 当前句"并留出余量；
  // 超出后按插入顺序淘汰（对话流本身就是时序的，FIFO 比 LRU 更省一个链表）。
  static const int _capacity = 128;
  final Map<String, TextPainter> _painters = <String, TextPainter>{};
  final List<String> _order = <String>[];
  // 被淘汰但还没释放的 TextPainter。不能在淘汰现场就 dispose：同一个 paint
  // 里可能已经取出了某个 painter（例如正文），紧接着的影子/描边 layout 把它
  // 挤出了缓存，之后再用它画就会打到已释放的原生段落。这里先挂起，等本次
  // paint 结束（FramePainter.paint 的 finally）再统一释放。
  final List<TextPainter> _retired = <TextPainter>[];

  TextPainter layout(String text, TextStyle style, double maxWidth, String key) {
    final cached = _painters[key];
    if (cached != null) {
      return cached;
    }
    final painter = TextPainter(
      text: TextSpan(text: text, style: style),
      textDirection: TextDirection.ltr,
    );
    painter.layout(maxWidth: maxWidth);
    if (_order.length >= _capacity) {
      final oldest = _order.removeAt(0);
      final evicted = _painters.remove(oldest);
      if (evicted != null) {
        _retired.add(evicted);
      }
    }
    _painters[key] = painter;
    _order.add(key);
    return painter;
  }

  /// 释放本轮不再被引用的 painter。只在一次 paint 全部画完之后调用。
  void flushRetired() {
    if (_retired.isEmpty) {
      return;
    }
    for (final painter in _retired) {
      painter.dispose();
    }
    _retired.clear();
  }

  void dispose() {
    flushRetired();
    for (final painter in _painters.values) {
      painter.dispose();
    }
    _painters.clear();
    _order.clear();
  }
}

// 进程级单例：FramePainter 每帧都会重建（CustomPainter 的正常用法），缓存必须
// 活得比它久；播放页销毁时由 [clearTextLayoutCache] 收尾。
final _TextLayoutCache _textLayoutCache = _TextLayoutCache();

/// 释放排版缓存里的 TextPainter（原生段落对象）。播放页退出时调用。
void clearTextLayoutCache() => _textLayoutCache.dispose();

class FramePainter extends CustomPainter {
  final ui.Image? image;

  /// 静态 CG → 动态 CG 过渡期间的临时静态底图：底层视频首帧尚未解码就绪时
  /// 先画在当前透明前景帧之下，彻底消除黑闪。
  final ui.Image? coverImage;

  /// 与 [image] 或底层 GPU 表面配套的文字覆盖层（引擎坐标系）。
  final List<TextRun> runs;

  /// GPU 透明文字模式下的逻辑画布尺寸（image 为 null 时用于 BoxFit.contain 映射）。
  final int canvasWidth;
  final int canvasHeight;

  /// 为 true 时不填充黑底，供叠加在底层 GPU Texture(textureId) 或 BgMovieLayer 之上使用。
  final bool transparentBackground;

  const FramePainter(
    this.image, {
    this.coverImage,
    this.runs = const <TextRun>[],
    this.canvasWidth = 0,
    this.canvasHeight = 0,
    this.transparentBackground = false,
  });

  @override
  void paint(Canvas canvas, Size size) {
    if (!transparentBackground && coverImage == null) {
      canvas.drawRect(
          Offset.zero & size, Paint()..color = const Color(0xFF000000));
    }
    final cover = coverImage;
    if (cover != null) {
      paintImage(
        canvas: canvas,
        rect: Offset.zero & size,
        image: cover,
        fit: BoxFit.contain,
        filterQuality: FilterQuality.medium,
      );
    }
    final img = image;
    var logicalWidth = canvasWidth;
    var logicalHeight = canvasHeight;
    if (img != null) {
      paintImage(
        canvas: canvas,
        rect: Offset.zero & size,
        image: img,
        fit: BoxFit.contain,
        filterQuality: FilterQuality.medium,
      );
      logicalWidth = img.width;
      logicalHeight = img.height;
    }
    if (runs.isEmpty || logicalWidth <= 0 || logicalHeight <= 0) {
      return;
    }
    // 文字坐标是引擎坐标系（与位图/GPU 画布同尺寸），必须按 paintImage 同一套 contain
    // 计算落到屏幕上的矩形，否则留边或裁切时会和画面错位。
    final fitted = applyBoxFit(
      BoxFit.contain,
      Size(logicalWidth.toDouble(), logicalHeight.toDouble()),
      size,
    );
    final rect =
        Alignment.center.inscribe(fitted.destination, Offset.zero & size);
    final scale = rect.width / logicalWidth;
    if (scale <= 0) {
      return;
    }
    canvas.save();
    canvas.clipRect(rect);
    try {
      for (final run in runs) {
        _paintRun(canvas, run, rect, scale);
      }
    } finally {
      canvas.restore();
      // 本次绘制全部结束，本轮被淘汰的 TextPainter 现在才真的没有引用。
      _textLayoutCache.flushRetired();
    }
  }

  void _paintRun(Canvas canvas, TextRun run, Rect rect, double scale) {
    final fontSize = run.size * scale;
    if (run.text.isEmpty || fontSize <= 0) {
      return;
    }
    final weight = run.bold ? FontWeight.bold : FontWeight.normal;
    final maxWidth = run.width > 0 ? run.width * scale : double.infinity;
    final left = rect.left + run.x * scale;
    final baseline = rect.top + run.y * scale;
    // 缓存键带上字号（scale 已折进去）与折行宽度：缩放/旋转屏幕后同一句文本
    // 必须重新排版，键里的数值就是这两者的最终像素值。
    final baseKey = '${run.text}\u0000$fontSize\u0000${run.bold}\u0000$maxWidth';

    // 阴影/描边只是同一段文字换画笔，字号与折行宽度都一样，所以共用正文的
    // ascent 定位顶边，不必各测一次基线。
    const nativeFontFamily = 'KizunaVN';
    const nativeLocale = Locale('zh', 'Hans');
    final fill = _textLayoutCache.layout(
      run.text,
      TextStyle(
        fontFamily: nativeFontFamily,
        locale: nativeLocale,
        fontSize: fontSize,
        fontWeight: weight,
        color: Color(run.color),
      ),
      maxWidth,
      '$baseKey\u0000fill\u0000${run.color}',
    );
    final ascent =
        fill.computeDistanceToActualBaseline(TextBaseline.alphabetic);

    // 顺序照原引擎：阴影 → 描边 → 正文。阴影/描边先画，正文才不会被盖住。
    if (run.shadow != 0) {
      // 阴影沿用正文的 alpha（约六成浓度）：正文淡出时阴影一起变淡，不会留下硬边。
      final alpha = (((run.color >> 24) & 0xFF) * 0.6).round();
      final offset = run.shadow * scale;
      final painter = _textLayoutCache.layout(
        run.text,
        TextStyle(
          fontFamily: nativeFontFamily,
          locale: nativeLocale,
          fontSize: fontSize,
          fontWeight: weight,
          color: Color.fromARGB(alpha, 0, 0, 0),
        ),
        maxWidth,
        '$baseKey\u0000shadow\u0000$alpha',
      );
      painter.paint(canvas, Offset(left + offset, baseline + offset - ascent));
    }
    if (((run.outline >> 24) & 0xFF) != 0) {
      // 圆角描边并适度收窄线宽，兼顾中文楷体字形清晰度与浅色 CG 背景上的对比度。
      final strokeWidth = math.max(1.0, 1.45 * scale);
      final painter = _textLayoutCache.layout(
        run.text,
        TextStyle(
          fontFamily: nativeFontFamily,
          locale: nativeLocale,
          fontSize: fontSize,
          fontWeight: weight,
          foreground: Paint()
            ..style = PaintingStyle.stroke
            ..strokeWidth = strokeWidth
            ..strokeJoin = StrokeJoin.round
            ..color = Color(run.outline),
        ),
        maxWidth,
        '$baseKey\u0000outline\u0000${run.outline}\u0000$strokeWidth',
      );
      painter.paint(canvas, Offset(left, baseline - ascent));
    }
    fill.paint(canvas, Offset(left, baseline - ascent));
  }

  @override
  bool shouldRepaint(FramePainter oldDelegate) =>
      oldDelegate.image != image ||
      oldDelegate.coverImage != coverImage ||
      oldDelegate.canvasWidth != canvasWidth ||
      oldDelegate.canvasHeight != canvasHeight ||
      oldDelegate.transparentBackground != transparentBackground ||
      !listEquals(oldDelegate.runs, runs);
}

class FrameView extends StatefulWidget {
  final Uint8List? bytes;
  final int width;
  final int height;

  /// 位图内容号：只有像素真的变了才自增（见 FrameData.bitmap）。像素缓冲会被合成侧
  /// 复用，所以不能用对象身份判断"同不同一张图"。
  final int bitmap;

  /// 与 [bytes] 同批发布的文字覆盖层；画在帧位图之上。
  final List<TextRun> runs;

  /// 解码忙闲回报（可选）：合成侧据此做背压，解码没跑完就不去要新帧。
  final ValueChanged<bool>? onDecoding;

  const FrameView(
      {super.key,
      required this.bytes,
      required this.width,
      required this.height,
      this.bitmap = 0,
      this.runs = const <TextRun>[],
      this.onDecoding});

  @override
  State<FrameView> createState() => _FrameViewState();
}

class _FrameViewState extends State<FrameView> {
  ui.Image? _image;
  int? _decodedBitmap;
  Uint8List? _pending;
  int _pendingWidth = 0;
  int _pendingHeight = 0;
  int _pendingBitmap = 0;
  // 解码是异步的：文字必须和同一帧的位图一起上屏，不能跟着 widget 立刻更新，
  // 否则新文字会先画在旧画面上错开一拍。
  List<TextRun> _pendingRuns = const <TextRun>[];
  List<TextRun> _imageRuns = const <TextRun>[];
  bool _decoding = false;
  bool _reported = false;
  // 回调缓存一份：解码 await 回来时 State 可能已经 dispose，那时不能再读 widget。
  ValueChanged<bool>? _onDecoding;

  @override
  void initState() {
    super.initState();
    _onDecoding = widget.onDecoding;
    _maybeDecode();
  }

  @override
  void didUpdateWidget(FrameView oldWidget) {
    super.didUpdateWidget(oldWidget);
    _onDecoding = widget.onDecoding;
    _maybeDecode();
  }

  @override
  void dispose() {
    // 解码还在飞时销毁：这里先把忙标记归零，_decodeLoop 的 finally 再报一次就是空操作，
    // 否则合成侧要等 _decodeStuckMs 兜底才恢复出帧。
    _report(false);
    _image?.dispose();
    _image = null;
    super.dispose();
  }

  void _report(bool value) {
    if (value == _reported) {
      return;
    }
    _reported = value;
    _onDecoding?.call(value);
  }

  void _maybeDecode() {
    _pending = widget.bytes;
    _pendingWidth = widget.width;
    _pendingHeight = widget.height;
    _pendingBitmap = widget.bitmap;
    _pendingRuns = widget.runs;
    if (_decoding) {
      return;
    }
    unawaited(_decodeLoop());
  }

  // 解码是 UI isolate 的重活（3.7MB RGBA → ui.Image）；串行且只保留最新帧，
  // 防止角色 CG 连续变化时解码队列把 UI 堵死。忙标记的进入/退出成对出现
  // （_decoding 只在循环外沿置位，_report 在函数入口与 finally 各一次），
  // 中途 return/continue 都不会漏报。
  Future<void> _decodeLoop() async {
    _decoding = true;
    _report(true);
    try {
      while (mounted) {
        final bytes = _pending;
        if (bytes == null) {
          return;
        }
        // 位图没换（只换了文字）：不必重新解码。缓冲会被复用，所以按 bitmap 号比，
        // 不能按 Uint8List 身份比。
        if (_pendingBitmap == _decodedBitmap && _image != null) {
          if (!identical(_pendingRuns, _imageRuns)) {
            _imageRuns = _pendingRuns;
            if (mounted) {
              setState(() {});
            }
          }
          _pending = null;
          return;
        }
        final width = _pendingWidth;
        final height = _pendingHeight;
        if (width <= 0 || height <= 0) {
          _decodedBitmap = _pendingBitmap;
          _pending = null;
          _imageRuns = _pendingRuns;
          final old = _image;
          _image = null;
          old?.dispose();
          if (mounted) {
            setState(() {});
          }
          return;
        }
        // 记下这次要解的是哪一版位图：解码期间 _pendingBitmap 可能被新帧改掉，
        // 回来时按它判断"这张图是不是已经过时了"。
        final decodedBitmap = _pendingBitmap;
        final ui.Image img;
        try {
          img = await decodeRgbaImage(bytes, width, height);
        } catch (_) {
          _pending = null;
          return;
        }
        if (!mounted) {
          img.dispose();
          return;
        }
        // 始终先展示这张已经解码完成的 ui.Image，严禁丢弃已完工帧导致 60fps 流水线饥饿掉帧；
        // 若解码期间有更新的帧到达，while 循环下一轮会立刻继续解最新帧。
        final old = _image;
        _image = img;
        _imageRuns = _pendingRuns;
        _decodedBitmap = decodedBitmap;
        old?.dispose();
        setState(() {});
        if (_pendingBitmap == decodedBitmap && identical(_pendingRuns, _imageRuns)) {
          _pending = null;
          return;
        }
      }
    } finally {
      _decoding = false;
      _report(false);
    }
  }

  @override
  Widget build(BuildContext context) {
    // RepaintBoundary：位图换帧只重绘自己这一层，不连累 Stack 里的兄弟控件
    // （文本框、按钮、overlay）重新光栅化。
    return RepaintBoundary(
      child: CustomPaint(painter: FramePainter(_image, runs: _imageRuns)),
    );
  }
}

/// 播放页的帧视图：位图由 [FrameBus] 驱动，帧到达只重建这一个 widget。
///
/// 以前播放页在 playerProvider 上 select(frameBytes)，每合成一帧就通知一次全局
/// state，播放页所有订阅者都得重算一遍选择器；拆出 FrameBus 后这条路径只走
/// ValueNotifier，不经过 Riverpod。
class FrameSourceView extends StatefulWidget {
  final FrameBus bus;
  final bool transparentBackground;

  const FrameSourceView({
    super.key,
    required this.bus,
    this.transparentBackground = false,
  });

  @override
  State<FrameSourceView> createState() => _FrameSourceViewState();
}

bool _isOpaqueSceneFrame(Uint8List bytes, int width, int height) {
  if (width <= 0 || height <= 0 || bytes.length < width * 4) {
    return true;
  }
  // bgMovie 透明前景帧会把整张画布 clear 为 alpha=0（仅底部绘制对话框/提示栏），
  // 静态场景帧始终以 alpha=255 铺底；抽检顶行左/中/右 3 像素即可 O(1) 精确区分。
  final aLeft = bytes[3];
  final aMid = bytes[((width ~/ 2) * 4) + 3];
  final aRight = bytes[((width - 1) * 4) + 3];
  return aLeft >= 250 && aMid >= 250 && aRight >= 250;
}

class _FrameSourceViewState extends State<FrameSourceView> {
  ui.Image? _image;
  ui.Image? _holdOpaqueImage;
  bool _isCurrentOpaque = true;
  int? _decodedBitmap;
  Uint8List? _pending;
  int _pendingWidth = 0;
  int _pendingHeight = 0;
  int _pendingBitmap = 0;
  int _lastGeneration = 0;
  List<TextRun> _pendingRuns = const <TextRun>[];
  List<TextRun> _imageRuns = const <TextRun>[];
  bool _decoding = false;
  bool _reported = false;
  FrameBus? _bus;

  @override
  void initState() {
    super.initState();
    _bus = widget.bus;
    widget.bus.frame.addListener(_onFrame);
    _onFrame();
  }

  @override
  void didUpdateWidget(FrameSourceView oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.bus == widget.bus) {
      return;
    }
    oldWidget.bus.frame.removeListener(_onFrame);
    _report(false);
    _bus = widget.bus;
    _lastGeneration = 0;
    widget.bus.frame.addListener(_onFrame);
    _onFrame();
  }

  void _replaceFrame(ui.Image? nextImg, {required bool isOpaque}) {
    final oldImage = _image;
    final oldHold = _holdOpaqueImage;
    _image = nextImg;
    _isCurrentOpaque = isOpaque;
    if (nextImg == null) {
      _holdOpaqueImage = null;
    } else if (isOpaque) {
      _holdOpaqueImage = nextImg;
    }
    if (oldImage != null &&
        !identical(oldImage, _image) &&
        !identical(oldImage, _holdOpaqueImage)) {
      oldImage.dispose();
    }
    if (oldHold != null &&
        !identical(oldHold, oldImage) &&
        !identical(oldHold, _image) &&
        !identical(oldHold, _holdOpaqueImage)) {
      oldHold.dispose();
    }
  }

  @override
  void dispose() {
    widget.bus.frame.removeListener(_onFrame);
    _report(false);
    _bus = null;
    _replaceFrame(null, isOpaque: true);
    super.dispose();
  }

  void _report(bool value) {
    if (value == _reported) {
      return;
    }
    _reported = value;
    _bus?.setDecoding(value);
  }

  // 直接在 FrameBus.publish 回调内立刻启动解码，省去先 setState 等下一拍 VSync 再
  // 经 FrameView.didUpdateWidget 启动解码的整拍延迟；只在 ui.Image 就绪时 setState 一次。
  void _onFrame() {
    final next = widget.bus.frame.value;
    if (next == null) {
      _pending = null;
      return;
    }
    if (next.generation == _lastGeneration) {
      return;
    }
    _lastGeneration = next.generation;
    _pending = next.bytes;
    _pendingWidth = next.width;
    _pendingHeight = next.height;
    _pendingBitmap = next.bitmap;
    _pendingRuns = next.runs;
    if (_decoding) {
      return;
    }
    unawaited(_decodeLoop());
  }

  Future<void> _decodeLoop() async {
    _decoding = true;
    _report(true);
    try {
      while (mounted) {
        final bytes = _pending;
        if (bytes == null) {
          return;
        }
        if (_pendingBitmap == _decodedBitmap && _image != null) {
          if (!identical(_pendingRuns, _imageRuns)) {
            _imageRuns = _pendingRuns;
            if (mounted) {
              setState(() {});
            }
          }
          _pending = null;
          return;
        }
        final width = _pendingWidth;
        final height = _pendingHeight;
        if (width <= 0 || height <= 0) {
          _decodedBitmap = _pendingBitmap;
          _pending = null;
          _imageRuns = _pendingRuns;
          _replaceFrame(null, isOpaque: true);
          if (mounted) {
            setState(() {});
          }
          return;
        }
        final decodedBitmap = _pendingBitmap;
        final decodedRuns = _pendingRuns;
        final isOpaque = _isOpaqueSceneFrame(bytes, width, height);
        final ui.Image img;
        _bus?.setDecodingBuffer(bytes);
        try {
          img = await decodeRgbaImage(bytes, width, height);
        } catch (_) {
          _pending = null;
          return;
        } finally {
          _bus?.setDecodingBuffer(null);
        }
        if (!mounted) {
          img.dispose();
          return;
        }
        // 总是立即上屏刚解码完成的帧，不丢弃已完成工作，杜绝 60fps 流水线饥饿掉帧。
        _replaceFrame(img, isOpaque: isOpaque);
        _imageRuns = (_pendingBitmap == decodedBitmap) ? _pendingRuns : decodedRuns;
        _decodedBitmap = decodedBitmap;
        setState(() {});
        if (isOpaque) {
          final bus = _bus;
          if (bus != null) {
            WidgetsBinding.instance.addPostFrameCallback((_) {
              if (mounted && identical(_bus, bus)) {
                bus.opaqueFrameSeq.value = bus.opaqueFrameSeq.value + 1;
              }
            });
          }
        }
        if (_pendingBitmap == decodedBitmap && identical(_pendingRuns, _imageRuns)) {
          _pending = null;
          return;
        }
      }
    } finally {
      _decoding = false;
      _report(false);
    }
  }

  @override
  Widget build(BuildContext context) {
    return ValueListenableBuilder<GpuSurfaceBinding?>(
      valueListenable: widget.bus.gpuSurface,
      builder: (context, gpu, _) {
        if (gpu != null) {
          return Stack(
            fit: StackFit.expand,
            children: <Widget>[
              Texture(
                textureId: gpu.textureId,
                filterQuality: FilterQuality.medium,
              ),
              ValueListenableBuilder<List<TextRun>>(
                valueListenable: widget.bus.gpuRuns,
                builder: (context, runs, _) {
                  if (runs.isEmpty) {
                    return const SizedBox.shrink();
                  }
                  return RepaintBoundary(
                    child: CustomPaint(
                      painter: FramePainter(
                        null,
                        runs: runs,
                        canvasWidth: gpu.canvasWidth,
                        canvasHeight: gpu.canvasHeight,
                        transparentBackground: true,
                      ),
                    ),
                  );
                },
              ),
            ],
          );
        }
        return ValueListenableBuilder<bool>(
          valueListenable: widget.bus.bgMovieMounted,
          builder: (context, bgMounted, _) {
            return ValueListenableBuilder<bool>(
              valueListenable: widget.bus.bgMovieFirstFrameReady,
              builder: (context, movieReady, _) {
                final hasBg = widget.transparentBackground || bgMounted;
                final cover = (hasBg &&
                        !movieReady &&
                        !_isCurrentOpaque &&
                        _holdOpaqueImage != null)
                    ? _holdOpaqueImage
                    : null;
                return RepaintBoundary(
                  child: CustomPaint(
                    painter: FramePainter(
                      _image,
                      coverImage: cover,
                      runs: _imageRuns,
                      transparentBackground: hasBg,
                    ),
                  ),
                );
              },
            );
          },
        );
      },
    );
  }
}
