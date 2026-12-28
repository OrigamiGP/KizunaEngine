import 'package:card_settings_ui/card_settings_ui.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';
import 'package:kizuna_engine/core/settings/settings_snapshot.dart';
import 'package:kizuna_engine/l10n/app_localizations.dart';

import '../../viewmodel/settings_notifier.dart';
import '../widgets/settings_scaffold.dart';
import '../widgets/game_root_tile.dart';

/// 游戏相关设置：根目录 + 消息框开关。
class GameSettingsScreen extends ConsumerWidget {
  const GameSettingsScreen({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final l10n = AppLocalizations.of(context);
    final settings = ref.watch(appSettingsProvider).valueOrDefault;
    return SettingsScaffold(
      title: l10n.gameSettingsTitle,
      sections: <AbstractSettingsSection>[
        SettingsSection(
          title: Text(l10n.settingsSectionGame),
          tiles: <AbstractSettingsTile>[
            const GameRootTile(),
            SettingsTile.switchTile(
              leading: const Icon(Icons.chat_bubble_outline),
              title: Text(l10n.gameSettingsShowMessageFrame),
              initialValue: settings.showMessageFrame,
              onToggle: (value) {
                ref
                    .read(appSettingsProvider.notifier)
                    .setShowMessageFrame(
                      value ?? !settings.showMessageFrame,
                    );
              },
            ),
            SettingsTile.switchTile(
              leading: const Icon(Icons.speed_outlined),
              title: Text(l10n.gameSettingsHighRefreshRate),
              description: Text(l10n.gameSettingsHighRefreshRateNote),
              initialValue: settings.highRefreshRate,
              onToggle: (value) {
                ref
                    .read(appSettingsProvider.notifier)
                    .setHighRefreshRate(
                      value ?? !settings.highRefreshRate,
                    );
              },
            ),
            SettingsTile.switchTile(
              leading: const Icon(Icons.layers_outlined),
              title: const Text('GPU 硬件合成 (OpenGL ES 3.0)'),
              description: const Text(
                '原生 GPU 合成双线性缩放、高斯模糊、3-Pass 残影与全部转场；关闭可随时切回 CPU 路径对照',
              ),
              initialValue: settings.gpuCompositing,
              onToggle: (value) {
                ref
                    .read(appSettingsProvider.notifier)
                    .setGpuCompositing(
                      value ?? !settings.gpuCompositing,
                    );
              },
            ),
            SettingsTile.navigation(
              leading: const Icon(Icons.memory_outlined),
              title: const Text('GPU 硬件合成诊断 (GLES 3.0)'),
              description: const Text('Phase 3 独立管线冒烟测试（色彩/方向/60fps/生命周期）'),
              onPressed: (context) => context.push('/gpu-smoke'),
            ),
          ],
        ),
      ],
    );
  }
}
