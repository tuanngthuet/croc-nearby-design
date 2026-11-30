import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'media.dart';
import 'remote_input.dart';
import 'remote_keyboard.dart';
import 'platform_files.dart';
import 'transfers.dart';

class StreamingView extends StatelessWidget {
  const StreamingView({required this.transfers, super.key});
  final Transfers transfers;

  @override
  Widget build(BuildContext context) {
    final media = transfers.media;
    final live = media?.state == 'streaming';
    if (live && media!.texture != null) {
      return LayoutBuilder(builder: (context, bounds) {
        final compact = bounds.maxHeight < 440;
        return Padding(
          padding: EdgeInsets.all(compact ? 12 : 24),
          child:
              Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
            if (!compact) ...[
              Text(
                  'Màn hình của ${transfers.connection?['name'] ?? 'thiết bị đã kết nối'}',
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: Theme.of(context).textTheme.titleLarge),
              const SizedBox(height: 12),
            ],
            Expanded(
                child: ScreenVideoPlayer(
              media: media,
              texture: media.texture!,
              width: media.videoWidth,
              height: media.videoHeight,
              onFullscreen: () => _showFullscreen(context, media),
            )),
            const SizedBox(height: 12),
            Wrap(
              alignment: WrapAlignment.spaceBetween,
              crossAxisAlignment: WrapCrossAlignment.center,
              spacing: 8,
              runSpacing: 8,
              children: [
                Text(
                    '${media.videoWidth}×${media.videoHeight} · ${(media.targetBitrate / 1000000).toStringAsFixed(1)} Mbps · ${media.frames} khung hình',
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis),
                _RemoteControlTools(media: media),
                FilledButton.icon(
                    onPressed: transfers.stopSharing,
                    icon: const Icon(Icons.stop),
                    label: const Text('Dừng chia sẻ')),
              ],
            ),
          ]),
        );
      });
    }
    return ListView(padding: const EdgeInsets.all(24), children: [
      Text('Chia sẻ màn hình',
          style: Theme.of(context).textTheme.headlineMedium),
      const SizedBox(height: 8),
      const Text('H.264 · màn hình sắc nét · độ trễ thấp'),
      const SizedBox(height: 24),
      if (media?.error != null)
        Text(media!.error!,
            style: TextStyle(color: Theme.of(context).colorScheme.error)),
      if (transfers.job?.route == 'quic_udp_lan' &&
          transfers.job?.error != null)
        Text(transfers.job!.error!,
            style: TextStyle(color: Theme.of(context).colorScheme.error)),
      if (media?.available != true)
        Padding(
            padding: const EdgeInsets.all(16),
            child: Text(media?.reason ?? 'Đang kiểm tra bộ xử lý video…')),
      if (live) ...[
        Padding(
            padding: const EdgeInsets.symmetric(vertical: 40),
            child: Column(children: [
              Icon(
                  media!.starting
                      ? Icons.hourglass_empty
                      : Icons.screen_share_outlined,
                  size: 56),
              const SizedBox(height: 16),
              Text(media.starting
                  ? 'Đang chuẩn bị video…'
                  : 'Màn hình của bạn đang được chia sẻ'),
            ])),
        SwitchListTile.adaptive(
          contentPadding: EdgeInsets.zero,
          title: const Text('Cho phép thiết bị kia điều khiển'),
          subtitle: const Text(
              'Chuột, bàn phím và cảm ứng. Bạn có thể thu hồi bất cứ lúc nào.'),
          value: media.controlAllowed,
          onChanged: media.starting
              ? null
              : (enabled) async {
                  try {
                    await media.setControlAllowed(enabled);
                  } catch (error) {
                    if (context.mounted) {
                      ScaffoldMessenger.of(context)
                          .showSnackBar(SnackBar(content: Text('$error')));
                    }
                  }
                },
        ),
        const SizedBox(height: 16),
        Text(
            'Đường truyền: QUIC / UDP LAN · ${media.frames} khung hình · bỏ ${media.dropped}'),
        const SizedBox(height: 16),
        Align(
            alignment: Alignment.centerLeft,
            child: FilledButton.icon(
                onPressed: transfers.stopSharing,
                icon: const Icon(Icons.stop),
                label: const Text('Dừng chia sẻ'))),
      ] else ...[
        if (transfers.busy && transfers.job?.route == 'quic_udp_lan') ...[
          const Text('Đang chuẩn bị chia sẻ với thiết bị đã kết nối.'),
          TextButton(
              onPressed: transfers.stopSharing,
              child: const Text('Hủy chia sẻ')),
        ],
        const SizedBox(height: 16),
        Text('Đã kết nối với ${transfers.connection?['name'] ?? ''}',
            style: Theme.of(context).textTheme.titleMedium),
        const SizedBox(height: 16),
        Align(
            alignment: Alignment.centerLeft,
            child: FilledButton.icon(
                onPressed: media?.available == true &&
                        !transfers.busy &&
                        !transfers.peerBusy
                    ? () {
                        try {
                          transfers.startMedia(
                              transfers.connection!['peer_token'] as String);
                        } catch (e) {
                          ScaffoldMessenger.of(context)
                              .showSnackBar(SnackBar(content: Text('$e')));
                        }
                      }
                    : null,
                icon: const Icon(Icons.screen_share_outlined),
                label: const Text('Chia sẻ màn hình'))),
        const SizedBox(height: 24),
        const Text(
            'Chia sẻ tới thiết bị đã kết nối. Bạn có thể dừng bất cứ lúc nào.'),
      ],
    ]);
  }
}

/// The texture is fitted against both available dimensions, including portrait
/// screens in short desktop windows. Fullscreen reuses the same native texture.
class ScreenVideoPlayer extends StatelessWidget {
  const ScreenVideoPlayer(
      {super.key,
      required this.texture,
      required this.width,
      required this.height,
      required this.onFullscreen,
      this.fullscreen = false,
      this.media});
  final int texture, width, height;
  final VoidCallback onFullscreen;
  final bool fullscreen;
  final MediaController? media;

  @override
  Widget build(BuildContext context) =>
      LayoutBuilder(builder: (context, bounds) {
        final videoSize = applyBoxFit(
          BoxFit.contain,
          Size(width > 0 ? width.toDouble() : 1280,
              height > 0 ? height.toDouble() : 720),
          bounds.biggest,
        ).destination;
        final surfaceSize = fullscreen ? bounds.biggest : videoSize;
        final surface = SizedBox(
          key: const ValueKey('stream-player-surface'),
          width: surfaceSize.width,
          height: surfaceSize.height,
          child: ColoredBox(
            color: Colors.black,
            child: Stack(fit: StackFit.expand, children: [
              if (media != null &&
                  (Theme.of(context).platform == TargetPlatform.android ||
                      Theme.of(context).platform == TargetPlatform.iOS))
                RemoteInputSurface(
                    media: media!,
                    child: Center(
                        child: SizedBox(
                      key: const ValueKey('stream-video-frame'),
                      width: videoSize.width,
                      height: videoSize.height,
                      child: Texture(textureId: texture),
                    )))
              else
                Center(
                    child: SizedBox(
                  key: const ValueKey('stream-video-frame'),
                  width: videoSize.width,
                  height: videoSize.height,
                  child: media == null
                      ? Texture(textureId: texture)
                      : RemoteInputSurface(
                          media: media!, child: Texture(textureId: texture)),
                )),
              if (fullscreen && media != null && media!.controlAllowed)
                Positioned(
                    left: 8,
                    top: 8,
                    child: Material(
                        color: Colors.black54,
                        borderRadius: BorderRadius.circular(12),
                        child:
                            _RemoteControlTools(media: media!, light: true))),
              Positioned(
                  right: 8,
                  bottom: 8,
                  child: IconButton.filled(
                    key: const ValueKey('stream-fullscreen'),
                    tooltip: fullscreen
                        ? 'Thoát toàn màn hình (Esc)'
                        : 'Toàn màn hình',
                    style: IconButton.styleFrom(
                        backgroundColor: Colors.black54,
                        foregroundColor: Colors.white),
                    onPressed: onFullscreen,
                    icon: Icon(
                        fullscreen ? Icons.fullscreen_exit : Icons.fullscreen),
                  )),
            ]),
          ),
        );
        return fullscreen ? surface : Center(child: surface);
      });
}

Future<void> _showFullscreen(
    BuildContext context, MediaController media) async {
  final navigator = Navigator.of(context, rootNavigator: true);
  final closed = navigator.push<void>(MaterialPageRoute(
    builder: (_) => _FullscreenScreen(media: media),
    fullscreenDialog: true,
  ));
  try {
    await AppPlatform.setVideoFullscreen(true);
    await closed;
  } finally {
    await AppPlatform.setVideoFullscreen(false);
  }
}

class _FullscreenScreen extends StatefulWidget {
  const _FullscreenScreen({required this.media});
  final MediaController media;
  @override
  State<_FullscreenScreen> createState() => _FullscreenScreenState();
}

class _FullscreenScreenState extends State<_FullscreenScreen> {
  bool _closing = false;
  void _changed() {
    if (widget.media.state == 'streaming' && widget.media.texture != null) {
      return;
    }
    if (_closing) return;
    _closing = true;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      final route = ModalRoute.of(context)!;
      final navigator = Navigator.of(context);
      if (route.isCurrent) {
        navigator.pop();
      } else {
        navigator.removeRoute(route);
      }
    });
  }

  @override
  void initState() {
    super.initState();
    widget.media.addListener(_changed);
    _changed();
  }

  @override
  void dispose() {
    widget.media.removeListener(_changed);
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => Shortcuts(
        shortcuts: const {
          SingleActivator(LogicalKeyboardKey.escape): DismissIntent()
        },
        child: Actions(
            actions: {
              DismissIntent: CallbackAction<DismissIntent>(onInvoke: (_) {
                Navigator.of(context).pop();
                return null;
              }),
            },
            child: Focus(
                autofocus: true,
                child: Scaffold(
                  backgroundColor: Colors.black,
                  body: ListenableBuilder(
                      listenable: widget.media,
                      builder: (context, _) {
                        final media = widget.media;
                        return ScreenVideoPlayer(
                            media: media,
                            texture: media.texture ?? 0,
                            width: media.videoWidth,
                            height: media.videoHeight,
                            fullscreen: true,
                            onFullscreen: () => Navigator.of(context).pop());
                      }),
                ))),
      );
}

class _RemoteControlTools extends StatelessWidget {
  const _RemoteControlTools({required this.media, this.light = false});
  final MediaController media;
  final bool light;
  @override
  Widget build(BuildContext context) =>
      Wrap(crossAxisAlignment: WrapCrossAlignment.center, children: [
        IconButton(
          tooltip: media.controlAllowed
              ? (media.controlling ? 'Dừng điều khiển' : 'Điều khiển thiết bị')
              : 'Máy chia sẻ chưa cho phép điều khiển',
          color: light ? Colors.white : null,
          onPressed: media.controlAllowed
              ? () => media.setControlling(!media.controlling)
              : null,
          icon: Icon(media.controlling ? Icons.mouse : Icons.mouse_outlined),
        ),
        if (media.controlling) ...[
          if (Theme.of(context).platform == TargetPlatform.android ||
              Theme.of(context).platform == TargetPlatform.iOS)
            RemoteKeyboardButton(media: media, light: light),
          for (final action in [
            ('back', Icons.arrow_back, 'Quay lại'),
            ('home', Icons.home_outlined, 'Home'),
            ('recents', Icons.apps, 'Tác vụ gần đây')
          ])
            IconButton(
                tooltip: action.$3,
                color: light ? Colors.white : null,
                icon: Icon(action.$2),
                onPressed: () => media.sendInput([
                      {'type': 'system', 'action': action.$1}
                    ])),
        ],
      ]);
}
