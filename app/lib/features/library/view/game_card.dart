import 'dart:io';

import 'package:flutter/material.dart';
import 'package:kizuna_engine/l10n/app_localizations.dart';

import '../../../core/bridge/engine_bridge.dart';
import '../../../core/settings/settings_models.dart';

/// 游戏库列表模式卡片。
///
/// 支持三种尺寸：
/// * [LibraryListSize.large]：大图模式（默认），16:9 顶图 + 底部信息条；
/// * [LibraryListSize.medium]：中图横向卡片，左侧 16:9 缩略图 + 右侧信息；
/// * [LibraryListSize.compact]：紧凑横向条目，单屏可展示更多游戏。
///
/// 封面走 Image.file 按需解码并结合 cacheWidth 控内存，避免大库拖垮显存。
class GameCard extends StatelessWidget {
  final ScanEntry entry;
  final VoidCallback onTap;
  final LibraryListSize listSize;

  const GameCard({
    super.key,
    required this.entry,
    required this.onTap,
    this.listSize = LibraryListSize.large,
  });

  @override
  Widget build(BuildContext context) {
    return switch (listSize) {
      LibraryListSize.large => _buildLargeCard(context),
      LibraryListSize.medium => _buildHorizontalCard(
          context,
          thumbWidth: 132,
          minHeight: 74,
          cacheWidth: 480,
          titleMaxLines: 2,
          horizontalPad: 12,
          verticalPad: 8,
          iconSize: 22,
          compact: false,
        ),
      LibraryListSize.compact => _buildHorizontalCard(
          context,
          thumbWidth: 84,
          minHeight: 54,
          cacheWidth: 320,
          titleMaxLines: 1,
          horizontalPad: 10,
          verticalPad: 6,
          iconSize: 20,
          compact: true,
        ),
    };
  }

  Widget _buildLargeCard(BuildContext context) {
    final l10n = AppLocalizations.of(context);
    final theme = Theme.of(context);
    return Card(
      clipBehavior: Clip.antiAlias,
      margin: EdgeInsets.zero,
      child: InkWell(
        onTap: onTap,
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: <Widget>[
            AspectRatio(
              aspectRatio: 16 / 9,
              child: _CoverImage(
                entry: entry,
                fallbackLabel:
                    entry.name.isEmpty ? l10n.libraryCover : entry.name,
                cacheWidth: 960,
                placeholderStyle: theme.textTheme.displaySmall,
              ),
            ),
            Padding(
              padding: const EdgeInsets.fromLTRB(14, 10, 14, 12),
              child: Row(
                children: <Widget>[
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: <Widget>[
                        Text(
                          entry.name,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: theme.textTheme.titleMedium,
                        ),
                        const SizedBox(height: 2),
                        Text(
                          entry.brandName,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: theme.textTheme.bodySmall?.copyWith(
                            color: theme.colorScheme.onSurfaceVariant,
                          ),
                        ),
                      ],
                    ),
                  ),
                  if (entry.hasScript)
                    Icon(
                      Icons.play_circle_outline,
                      color: theme.colorScheme.primary,
                    ),
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }

  Widget _buildHorizontalCard(
    BuildContext context, {
    required double thumbWidth,
    required double minHeight,
    required int cacheWidth,
    required int titleMaxLines,
    required double horizontalPad,
    required double verticalPad,
    required double iconSize,
    required bool compact,
  }) {
    final l10n = AppLocalizations.of(context);
    final theme = Theme.of(context);
    return Card(
      clipBehavior: Clip.antiAlias,
      margin: EdgeInsets.zero,
      child: InkWell(
        onTap: onTap,
        child: ConstrainedBox(
          constraints: BoxConstraints(minHeight: minHeight),
          child: IntrinsicHeight(
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: <Widget>[
                SizedBox(
                  width: thumbWidth,
                  child: _CoverImage(
                    entry: entry,
                    fallbackLabel:
                        entry.name.isEmpty ? l10n.libraryCover : entry.name,
                    cacheWidth: cacheWidth,
                    placeholderStyle: compact
                        ? theme.textTheme.titleMedium
                        : theme.textTheme.headlineSmall,
                  ),
                ),
                Expanded(
                  child: Padding(
                    padding: EdgeInsets.symmetric(
                      horizontal: horizontalPad,
                      vertical: verticalPad,
                    ),
                    child: Column(
                      mainAxisAlignment: MainAxisAlignment.center,
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: <Widget>[
                        Text(
                          entry.name,
                          maxLines: titleMaxLines,
                          overflow: TextOverflow.ellipsis,
                          style: (compact
                                  ? theme.textTheme.titleSmall
                                  : theme.textTheme.titleMedium)
                              ?.copyWith(
                            fontSize: compact ? 13.5 : 14.5,
                            height: 1.25,
                          ),
                        ),
                        SizedBox(height: compact ? 2 : 3),
                        Text(
                          entry.brandName,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: (compact
                                  ? theme.textTheme.labelSmall
                                  : theme.textTheme.bodySmall)
                              ?.copyWith(
                            color: theme.colorScheme.onSurfaceVariant,
                          ),
                        ),
                      ],
                    ),
                  ),
                ),
                if (entry.hasScript)
                  Padding(
                    padding: EdgeInsets.only(right: horizontalPad),
                    child: Center(
                      child: Icon(
                        Icons.play_circle_outline,
                        size: iconSize,
                        color: theme.colorScheme.primary,
                      ),
                    ),
                  ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

/// 游戏库九宫格卡片（竖屏 3 列，宽屏自适应 4~5 列）。
///
/// 顶部封面使用 Expanded 填满除底部信息区外的剩余空间，配合外层
/// SliverGrid 的 mainAxisExtent 随文字缩放动态计算，保证任意字号下零溢出。
class GameGridCard extends StatelessWidget {
  final ScanEntry entry;
  final VoidCallback onTap;

  const GameGridCard({super.key, required this.entry, required this.onTap});

  @override
  Widget build(BuildContext context) {
    final l10n = AppLocalizations.of(context);
    final theme = Theme.of(context);
    return Card(
      clipBehavior: Clip.antiAlias,
      margin: EdgeInsets.zero,
      child: InkWell(
        onTap: onTap,
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: <Widget>[
            Expanded(
              child: _CoverImage(
                entry: entry,
                fallbackLabel:
                    entry.name.isEmpty ? l10n.libraryCover : entry.name,
                cacheWidth: 420,
                placeholderStyle: theme.textTheme.headlineMedium,
              ),
            ),
            Padding(
              padding: const EdgeInsets.fromLTRB(8, 6, 8, 7),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                mainAxisSize: MainAxisSize.min,
                children: <Widget>[
                  Text(
                    entry.name,
                    maxLines: 2,
                    overflow: TextOverflow.ellipsis,
                    style: theme.textTheme.bodySmall?.copyWith(
                      fontWeight: FontWeight.w600,
                      height: 1.2,
                    ),
                  ),
                  const SizedBox(height: 2),
                  Text(
                    entry.brandName,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: theme.textTheme.labelSmall?.copyWith(
                      color: theme.colorScheme.onSurfaceVariant,
                    ),
                  ),
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _CoverImage extends StatelessWidget {
  final ScanEntry entry;
  final String fallbackLabel;
  final int cacheWidth;
  final TextStyle? placeholderStyle;

  const _CoverImage({
    required this.entry,
    required this.fallbackLabel,
    required this.cacheWidth,
    required this.placeholderStyle,
  });

  @override
  Widget build(BuildContext context) {
    if (entry.coverPath.isEmpty) {
      return _CoverPlaceholder(label: fallbackLabel, style: placeholderStyle);
    }
    return Image.file(
      File(entry.coverPath),
      fit: BoxFit.cover,
      cacheWidth: cacheWidth,
      errorBuilder: (context, error, stackTrace) {
        return _CoverPlaceholder(label: fallbackLabel, style: placeholderStyle);
      },
    );
  }
}

class _CoverPlaceholder extends StatelessWidget {
  final String label;
  final TextStyle? style;

  const _CoverPlaceholder({required this.label, this.style});

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Container(
      color: theme.colorScheme.surfaceContainerHigh,
      alignment: Alignment.center,
      child: Text(
        label.isEmpty ? '?' : label.substring(0, 1),
        style: style ?? theme.textTheme.displaySmall,
      ),
    );
  }
}
