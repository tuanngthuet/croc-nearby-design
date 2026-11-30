import 'dart:async';
import 'dart:convert';
import 'dart:math' as math;

import 'package:desktop_drop/desktop_drop.dart';
import 'package:flutter/material.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
import 'package:qr_flutter/qr_flutter.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'transfers.dart';
import 'crocdrop.dart';
import 'engine.dart' show PartialUsage;
import 'platform_files.dart';
import 'streaming.dart';
import 'croc_chat.dart';

Future<void> main() async {
  WidgetsFlutterBinding.ensureInitialized();
  LicenseRegistry.addLicense(() async* {
    yield LicenseEntryWithLineBreaks(['AirHand'],
        await rootBundle.loadString('assets/licenses/airhand.txt'));
    yield LicenseEntryWithLineBreaks(['firebase_recv'],
        await rootBundle.loadString('assets/licenses/firebase_recv.txt'));
  });
  await AppPlatform.initialize();
  final preferences = await SharedPreferences.getInstance();
  runApp(CrocApp(preferences: preferences));
}

class CrocApp extends StatefulWidget {
  const CrocApp({required this.preferences, super.key});

  final SharedPreferences preferences;

  @override
  State<CrocApp> createState() => _CrocAppState();
}

class _CrocAppState extends State<CrocApp> with WidgetsBindingObserver {
  late final Transfers transfers = Transfers(widget.preferences);

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state == AppLifecycleState.resumed) transfers.onResumed();
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    transfers.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return MaterialApp(
      title: 'Croc',
      debugShowCheckedModeBanner: false,
      theme: ThemeData(
        useMaterial3: true,
        scaffoldBackgroundColor: const Color(0xffedf1f5),
        colorScheme: ColorScheme.fromSeed(
          seedColor: const Color(0xff496781),
          primary: const Color(0xff334f67),
          surface: const Color(0xfffafbf9),
        ),
        inputDecorationTheme: const InputDecorationTheme(
          border: OutlineInputBorder(),
        ),
      ),
      home: Home(transfers: transfers),
    );
  }
}

class Home extends StatefulWidget {
  const Home({required this.transfers, super.key});
  final Transfers transfers;

  @override
  State<Home> createState() => _HomeState();
}

class _HomeState extends State<Home> {
  bool _crocLegacy = false;
  bool _dropStreaming = false;
  static const _navigation = <(String, IconData)>[
    ('CrocDrop + Streaming', Icons.radar_rounded),
    ('Croc Chat', Icons.chat_bubble_outline_rounded),
  ];

  late final TextEditingController _destination;
  final _code = TextEditingController();
  int _page = 0;
  int _lastFeature = 0;
  bool _dropping = false;
  bool _crocReceive = false;
  bool _autoDiscoveryRequested = false;
  String? _dropAttempt;
  String? _mediaAttempt;
  Timer? _successReturn;

  Transfers get transfers => widget.transfers;

  @override
  void initState() {
    super.initState();
    _destination = TextEditingController(text: transfers.destination);
    transfers.addListener(_autoDiscover);
    WidgetsBinding.instance.addPostFrameCallback((_) => _autoDiscover());
  }

  @override
  void dispose() {
    _successReturn?.cancel();
    transfers.removeListener(_autoDiscover);
    _destination.dispose();
    _code.dispose();
    super.dispose();
  }

  void _notify(String message) {
    if (!mounted) return;
    ScaffoldMessenger.of(context)
        .showSnackBar(SnackBar(content: Text(message)));
  }

  Future<void> _act(Future<void> Function() operation) async {
    try {
      await operation();
    } on Object catch (error) {
      _notify(error.toString());
    }
  }

  void _autoDiscover() {
    final mediaJob = transfers.job;
    if (transfers.media?.state != 'streaming') _mediaAttempt = null;
    if (transfers.media?.state == 'streaming' &&
        mediaJob != null &&
        (mediaJob.request['media'] == true ||
            mediaJob.route == 'quic_udp_lan')) {
      final attempt = '${mediaJob.id}:${mediaJob.attemptId}';
      if (_mediaAttempt != attempt) {
        _mediaAttempt = attempt;
        scheduleMicrotask(() {
          if (mounted) {
            setState(() => _dropStreaming = true);
            _navigate(0);
          }
        });
      }
    }
    _watchDropTask();
    if (transfers.nearbyActive) _autoDiscoveryRequested = true;
    if (!mounted ||
        _page != 0 ||
        !transfers.ready ||
        transfers.nearbyActive ||
        transfers.nearbyChanging ||
        _autoDiscoveryRequested) {
      return;
    }
    _autoDiscoveryRequested = true;
    scheduleMicrotask(() {
      if (mounted && _page == 0) {
        _act(() => transfers.setNearby(true));
      }
    });
  }

  void _watchDropTask() {
    final job = transfers.job;
    if (transfers.connection == null ||
        job == null ||
        job.request['connection'] == true ||
        job.request['media'] == true ||
        !{'nearby', 'lan_direct', 'wifi_direct', 'croc_relay'}
            .contains(job.route)) {
      return;
    }
    final attempt = '${job.id}:${job.attemptId}';
    if (_dropAttempt != attempt) {
      _dropAttempt = attempt;
      _successReturn?.cancel();
      _successReturn = null;
      scheduleMicrotask(() {
        if (mounted) _navigate(3);
      });
    }
    if (job.state == 'completed' && _successReturn == null) {
      _successReturn = Timer(const Duration(seconds: 2), () {
        if (mounted &&
            _dropAttempt == attempt &&
            identical(transfers.job, job)) {
          setState(() => _dropStreaming = false);
          _navigate(0);
          if (job.direction == TransferDirection.receive &&
              job.destination != null) {
            ScaffoldMessenger.of(context).showSnackBar(SnackBar(
              duration: const Duration(seconds: 15),
              content: Text(AppPlatform.isAndroid
                  ? 'Đã lưu vào thư mục bạn đã chọn.'
                  : 'Đã lưu tại ${job.destination}'),
              action: SnackBarAction(
                  label: 'Mở thư mục',
                  onPressed: () =>
                      _act(() => _openDirectory(job.destination!))),
            ));
          }
        }
      });
    }
  }

  void _startSend({List<String> paths = const [], String text = ''}) {
    transfers.send(paths: paths, text: text);
    setState(() => _page = 3);
  }

  void _dropSend(List<String> paths, String text, String token, bool wait) {
    transfers.sendNearby(paths, token, text: text, waitForPeer: wait);
    _navigate(3);
  }

  Future<void> _openDirectory(String directory) async {
    await AppPlatform.openFolder(directory);
  }

  Future<void> _composeText() async {
    final value = await showDialog<String>(
      context: context,
      builder: (_) => const ShareTextDialog(
          title: 'Gửi văn bản', actionLabel: 'Tạo mã gửi'),
    );
    if (mounted && value != null && value.isNotEmpty) _startSend(text: value);
  }

  Widget _connectionView() => CrocDropView(
        transfers: transfers,
        onSend: (paths, text, token, wait) =>
            _act(() async => _dropSend(paths, text, token, wait)),
        onConnect: (token, method) =>
            _act(() async => transfers.connectNearby(token, method: method)),
        onRetryDiscovery: () {
          // The explicit refresh owns restart; auto-start must not race it.
          _autoDiscoveryRequested = true;
          _act(transfers.refreshNearby);
        },
      );

  Widget _dropWorkspace() => Column(children: [
        if (transfers.connection != null)
          Padding(
            padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 12),
            child: SegmentedButton<bool>(
              segments: const [
                ButtonSegment(
                    value: false,
                    icon: Icon(Icons.folder_outlined),
                    label: Text('Gửi tệp')),
                ButtonSegment(
                    value: true,
                    icon: Icon(Icons.screen_share_outlined),
                    label: Text('Chia sẻ màn hình')),
              ],
              selected: {_dropStreaming},
              onSelectionChanged: (selection) =>
                  setState(() => _dropStreaming = selection.single),
            ),
          ),
        Expanded(
            child: transfers.connection != null && _dropStreaming
                ? StreamingView(transfers: transfers)
                : _connectionView()),
      ]);

  void _navigate(int index) {
    setState(() {
      _page = index;
      if (index < _navigation.length) _lastFeature = index;
    });
    if (index == 0) {
      _autoDiscoveryRequested = false;
      _autoDiscover();
    }
  }

  @override
  Widget build(BuildContext context) {
    return ListenableBuilder(
      listenable: transfers,
      builder: (context, _) {
        return LayoutBuilder(builder: (context, bounds) {
          final wide = bounds.maxWidth >= 760;
          final Widget page = switch (_page) {
            0 => _dropWorkspace(),
            1 => !_crocLegacy
                ? CrocChatView(
                    transfers: transfers,
                    onLegacy: () => setState(() => _crocLegacy = true))
                : Column(children: [
                    Padding(
                      padding: const EdgeInsets.symmetric(vertical: 16),
                      child: SegmentedButton<bool>(
                        segments: const [
                          ButtonSegment(
                              value: false,
                              label: Text('Gửi bằng mã'),
                              icon: Icon(Icons.upload_outlined)),
                          ButtonSegment(
                              value: true,
                              label: Text('Nhận bằng mã'),
                              icon: Icon(Icons.download_outlined)),
                        ],
                        selected: {_crocReceive},
                        onSelectionChanged: (value) => setState(() {
                          _crocReceive = value.single;
                        }),
                      ),
                    ),
                    TextButton.icon(
                        onPressed: () => setState(() => _crocLegacy = false),
                        icon: const Icon(Icons.forum_outlined),
                        label: const Text('Về hội thoại')),
                    Expanded(
                        child:
                            _crocReceive ? _receivePage() : _sendSurface(true)),
                  ]),
            3 => _tasksPage(),
            4 => _historyPage(),
            _ => SettingsPage(
                transfers: transfers,
                onSaved: () {
                  _destination.text = transfers.destination;
                  _notify('Đã lưu cài đặt');
                },
              ),
          };
          final request = transfers.job?.consent;
          final pairing = request != null &&
              {'pairing_display', 'pairing_input'}.contains(request['kind']);
          final scaffold = Scaffold(
            body: SafeArea(
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  if (wide) _sidebar(),
                  Expanded(
                    child: Column(
                      children: [
                        Row(
                          mainAxisAlignment: MainAxisAlignment.end,
                          children: [
                            IconButton(
                                tooltip: 'Tác vụ',
                                onPressed: () => _navigate(3),
                                icon: Badge(
                                    isLabelVisible: transfers.busy,
                                    child: const Icon(Icons.swap_horiz))),
                            IconButton(
                                tooltip: 'Lịch sử',
                                onPressed: () => _navigate(4),
                                icon: const Icon(Icons.history)),
                            IconButton(
                                tooltip: 'Cài đặt',
                                onPressed: () => _navigate(5),
                                icon: const Icon(Icons.settings_outlined)),
                          ],
                        ),
                        if (transfers.engineError != null)
                          MaterialBanner(
                            content: Text(
                                'Không thể mở croc engine: ${transfers.engineError}'),
                            actions: [
                              TextButton(
                                  onPressed: transfers.open,
                                  child: const Text('Thử lại')),
                            ],
                          ),
                        if (request != null && !pairing) _consentBanner(),
                        Expanded(child: page),
                      ],
                    ),
                  ),
                ],
              ),
            ),
            bottomNavigationBar: wide
                ? null
                : NavigationBar(
                    selectedIndex:
                        _page < _navigation.length ? _page : _lastFeature,
                    onDestinationSelected: _navigate,
                    destinations: [
                      for (final (label, icon) in _navigation)
                        NavigationDestination(icon: Icon(icon), label: label),
                    ],
                  ),
          );
          void cancelPairing() {
            if (request?['kind'] == 'pairing_display') {
              transfers.cancel();
            } else {
              transfers.respond(false);
            }
          }

          return PopScope(
            canPop: !pairing,
            onPopInvokedWithResult: (didPop, _) {
              if (!didPop && pairing) cancelPairing();
            },
            child: Stack(
              fit: StackFit.expand,
              children: [
                ExcludeSemantics(excluding: pairing, child: scaffold),
                if (pairing) ...[
                  const ModalBarrier(dismissible: false, color: Colors.black54),
                  FocusScope(
                    autofocus: true,
                    child: _PairingDialog(
                      key: ValueKey(
                          '${transfers.job!.id}:${transfers.job!.attemptId}:${request['request_id']}'),
                      request: request,
                      onCancel: cancelPairing,
                      onCode: transfers.respondPairingCode,
                    ),
                  ),
                ],
              ],
            ),
          );
        });
      },
    );
  }

  Widget _sidebar() {
    return Container(
      width: 208,
      margin: const EdgeInsets.all(12),
      decoration: BoxDecoration(
        color: Colors.white.withValues(alpha: .65),
        borderRadius: BorderRadius.circular(28),
        border: Border.all(color: Colors.white.withValues(alpha: .8)),
      ),
      padding: const EdgeInsets.fromLTRB(12, 28, 12, 18),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          const Padding(
            padding: EdgeInsets.only(left: 8, bottom: 34),
            child: Row(
              children: [
                CircleAvatar(
                  backgroundColor: Color(0xff202721),
                  foregroundColor: Colors.white,
                  child: Icon(Icons.send_rounded, size: 20),
                ),
                SizedBox(width: 9),
                Text('Croc', style: TextStyle(fontWeight: FontWeight.w700)),
              ],
            ),
          ),
          for (var i = 0; i < _navigation.length; i++)
            Material(
                color: Colors.transparent,
                borderRadius: BorderRadius.circular(14),
                child: ListTile(
                  shape: RoundedRectangleBorder(
                      borderRadius: BorderRadius.circular(14)),
                  selected: i == _page,
                  selectedTileColor: const Color(0xffe0e9f0),
                  hoverColor: Colors.white.withValues(alpha: .7),
                  leading: Icon(_navigation[i].$2),
                  title: Text(_navigation[i].$1),
                  onTap: () => _navigate(i),
                )),
          const Spacer(),
          ListTile(
            dense: true,
            leading: Icon(
              Icons.circle,
              size: 11,
              color: transfers.ready ? const Color(0xff417550) : Colors.grey,
            ),
            title: Text(transfers.nearbyActive
                ? 'CrocDrop đang hiển thị'
                : transfers.ready
                    ? 'Sẵn sàng'
                    : 'Đang ngoại tuyến'),
          ),
        ],
      ),
    );
  }

  Widget _sendSurface(bool wide) {
    final canSend = transfers.ready && !transfers.busy;
    return DropTarget(
      onDragEntered: (_) => setState(() => _dropping = canSend),
      onDragExited: (_) => setState(() => _dropping = false),
      onDragDone: (event) {
        setState(() => _dropping = false);
        if (canSend && event.files.isNotEmpty) {
          _act(() async {
            _startSend(paths: event.files.map((file) => file.path).toList());
          });
        }
      },
      child: ColoredBox(
        color: _dropping ? const Color(0xffe1ebe0) : Colors.transparent,
        child: Center(
          child: SingleChildScrollView(
            padding: const EdgeInsets.all(30),
            child: Column(
              children: [
                const SizedBox(
                  width: 300,
                  height: 220,
                  child: CustomPaint(
                    painter: _Dots(),
                    child: Center(
                      child: CircleAvatar(
                        radius: 39,
                        backgroundColor: Color(0xff202721),
                        foregroundColor: Colors.white,
                        child: Icon(Icons.send_rounded, size: 35),
                      ),
                    ),
                  ),
                ),
                Text(
                  _dropping ? 'Thả để gửi' : 'Chia sẻ tệp',
                  style: Theme.of(context).textTheme.headlineMedium?.copyWith(
                        fontWeight: FontWeight.w700,
                      ),
                ),
                const SizedBox(height: 8),
                Text(
                  _dropping
                      ? 'Thả nội dung để tạo mã gửi.'
                      : 'Chọn tệp, thư mục hoặc văn bản để chia sẻ bằng mã croc.',
                  textAlign: TextAlign.center,
                ),
                const SizedBox(height: 22),
                Wrap(
                  spacing: 10,
                  runSpacing: 10,
                  alignment: WrapAlignment.center,
                  children: [
                    FilledButton.icon(
                      icon: const Icon(Icons.attach_file),
                      label: const Text('Chọn tệp'),
                      onPressed: !canSend
                          ? null
                          : () => _act(() async {
                                final files = await openFiles();
                                if (mounted && files.isNotEmpty) {
                                  _startSend(
                                      paths: files
                                          .map((file) => file.path)
                                          .toList());
                                }
                              }),
                    ),
                    OutlinedButton.icon(
                      icon: const Icon(Icons.folder_open),
                      label: const Text('Thư mục'),
                      onPressed: !canSend
                          ? null
                          : () => _act(() async {
                                final path =
                                    await getDirectoryPath(forSending: true);
                                if (mounted && path != null) {
                                  _startSend(paths: [path]);
                                }
                              }),
                    ),
                    OutlinedButton(
                      onPressed: !canSend ? null : () => _act(_composeText),
                      child: const Text('Văn bản'),
                    ),
                  ],
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }

  Widget _receivePage() => _column('Nhận', [
        TextField(
          controller: _code,
          decoration: const InputDecoration(labelText: 'Mã croc'),
          autocorrect: false,
          enableSuggestions: false,
        ),
        const SizedBox(height: 16),
        TextField(
          controller: _destination,
          readOnly: AppPlatform.isAndroid,
          decoration: InputDecoration(
            labelText: 'Thư mục lưu',
            suffixIcon: IconButton(
              tooltip: 'Chọn thư mục',
              icon: const Icon(Icons.folder_open),
              onPressed: () => _act(() async {
                final path = await getDirectoryPath();
                if (mounted && path != null) _destination.text = path;
              }),
            ),
          ),
        ),
        const SizedBox(height: 16),
        Align(
          alignment: Alignment.centerLeft,
          child: FilledButton.icon(
            icon: const Icon(Icons.file_download_outlined),
            label: const Text('Kết nối'),
            onPressed: !transfers.ready || transfers.busy
                ? null
                : () => _act(() async {
                      await transfers.receive(
                          _code.text.trim(), _destination.text.trim());
                      if (transfers.busy) {
                        _code.clear();
                        _navigate(3);
                      }
                    }),
          ),
        ),
      ]);

  Widget _consentBanner() {
    final request = transfers.job!.consent!;
    final overwrite = request['kind'] == 'overwrite';
    final verify = request['kind'] == 'verify';
    final keyChanged = request['key_changed'] == true;
    final canTrust = request['can_trust'] == true;
    final connect = request['kind'] == 'connect';
    final message = verify
        ? '${keyChanged ? 'Tên này đã được lưu với khóa khác. ' : ''}'
            'Đối chiếu mã ${request['sas']} trên hai thiết bị.'
        : connect
            ? 'Kết nối với ${request['name']}? Sau khi xác nhận, hai thiết bị đều có thể gửi nội dung.'
            : overwrite
                ? 'Thay thế tệp ${request['name']}?'
                : request['media'] == true
                    ? 'Xem màn hình của ${request['name']} qua UDP trong mạng nội bộ?'
                    : request['text'] == true
                        ? 'Nhận văn bản (${formatBytes(request['bytes_total'] as int)})?'
                        : 'Nhận ${request['files_count']} tệp và ${request['folder_count']} thư mục '
                            '(${formatBytes(request['bytes_total'] as int)})?';
    return MaterialBanner(
      content: Text(message),
      actions: [
        TextButton(
            onPressed: () => transfers.respond(false),
            child: const Text('Từ chối')),
        if (verify && canTrust)
          OutlinedButton(
            onPressed: () => transfers.respond(true, trust: true),
            child: const Text('Mã trùng · Lưu tin cậy'),
          ),
        FilledButton(
            onPressed: () => transfers.respond(true),
            child: Text(verify ? 'Mã trùng khớp' : 'Đồng ý')),
      ],
    );
  }

  Widget _tasksPage() {
    final job = transfers.job;
    final code = job?.code;
    if (job == null) {
      return _column('Tác vụ', const [Text('Chưa có tác vụ truyền.')]);
    }
    if (transfers.connection != null &&
        job.request['connection'] != true &&
        {'nearby', 'lan_direct', 'wifi_direct', 'croc_relay'}
            .contains(job.route)) {
      return _dropProcessPage(job);
    }
    final progress = job.bytesTotal > 0
        ? (job.bytesDone / job.bytesTotal).clamp(0.0, 1.0).toDouble()
        : null;
    return _column('Tác vụ', [
      Text(
        switch ((job.direction, job.route)) {
          (TransferDirection.send, 'lan_direct') => 'Gửi Nearby qua LAN',
          (TransferDirection.receive, 'lan_direct') => 'Nhận Nearby qua LAN',
          (TransferDirection.send, 'nearby') => 'Gửi Nearby',
          (TransferDirection.receive, 'nearby') => 'Nhận Nearby',
          (TransferDirection.send, 'croc_relay') => 'Gửi Nearby qua relay',
          (TransferDirection.receive, 'croc_relay') => 'Nhận Nearby qua relay',
          (TransferDirection.send, 'wifi_direct') => 'Gửi qua Wi-Fi Direct',
          (TransferDirection.receive, 'wifi_direct') => 'Nhận qua Wi-Fi Direct',
          (TransferDirection.send, _) => 'Gửi bằng mã',
          (TransferDirection.receive, _) => 'Nhận bằng mã',
        },
        style: Theme.of(context).textTheme.titleLarge,
      ),
      const SizedBox(height: 8),
      Text(stateLabel(job.state)),
      if (job.skippedCount > 0)
        ExpansionTile(
          tilePadding: EdgeInsets.zero,
          title: Text('Đã bỏ qua ${job.skippedCount} liên kết tượng trưng'),
          children: [
            for (final path in job.skippedPaths)
              Align(
                alignment: Alignment.centerLeft,
                child: SelectableText(path),
              ),
            if (job.skippedCount > job.skippedPaths.length)
              Text('Hiển thị ${job.skippedPaths.length} mục đầu.'),
          ],
        ),
      if (job.request['wait_for_peer'] == true && job.state == 'connecting')
        const Text(
            'Trên thiết bị nhận, mở trang Nhận và chọn máy này trong danh sách Nearby.'),
      if (job.route == 'wifi_direct' && job.state == 'connecting')
        const Text('Cho phép kết nối Wi-Fi Direct nếu hệ điều hành yêu cầu.'),
      if (!job.terminal) ...[
        const SizedBox(height: 12),
        LinearProgressIndicator(value: progress),
      ],
      if (job.bytesTotal > 0) ...[
        const SizedBox(height: 8),
        Text('${formatBytes(job.bytesDone)} / ${formatBytes(job.bytesTotal)}'),
        if (job.resumedBytes > 0)
          Text('Dùng lại ${formatBytes(job.resumedBytes)} đã kiểm tra'),
        if (!job.terminal && job.speed > 0)
          Text('${formatBytes(job.speed.round())}/s'),
        if (job.estimatedRemaining != null)
          Text('Còn khoảng ${formatRemaining(job.estimatedRemaining!)}'),
      ],
      if (code != null) ...[
        const SizedBox(height: 20),
        Row(
          children: [
            Flexible(
                child: SelectableText(code,
                    style: Theme.of(context).textTheme.titleLarge)),
            IconButton(
              tooltip: 'Sao chép mã',
              icon: const Icon(Icons.copy),
              onPressed: () => _act(() async {
                await Clipboard.setData(ClipboardData(text: code));
                _notify('Đã sao chép mã');
              }),
            ),
          ],
        ),
        Align(
          alignment: Alignment.centerLeft,
          child:
              QrImageView(data: code, size: 150, backgroundColor: Colors.white),
        ),
      ],
      if (job.error != null) ...[
        const SizedBox(height: 12),
        SelectableText(job.error!),
      ],
      if (job.text != null && job.text!.isNotEmpty) ...[
        const SizedBox(height: 12),
        SelectionArea(child: Text(job.text!)),
      ],
      if (job.destination != null)
        Align(
          alignment: Alignment.centerLeft,
          child: TextButton.icon(
            icon: const Icon(Icons.folder_open),
            label: Text(AppPlatform.isAndroid
                ? 'Xuất tệp đã nhận'
                : 'Mở thư mục đã nhận'),
            onPressed: () => _act(() => _openDirectory(job.destination!)),
          ),
        ),
      const SizedBox(height: 16),
      Align(
        alignment: Alignment.centerLeft,
        child: !job.terminal
            ? OutlinedButton(
                onPressed: transfers.cancel, child: const Text('Hủy truyền'))
            : job.request.containsKey('saved_request_id') ||
                    job.request['saved_pair'] == true
                ? OutlinedButton(
                    onPressed: () => _navigate(1),
                    child: const Text('Về hội thoại'))
                : job.state != 'completed' && job.request.isNotEmpty
                    ? OutlinedButton(
                        onPressed: () => _act(() async {
                          transfers.retry();
                        }),
                        child: const Text('Thử lại'),
                      )
                    : null,
      ),
    ]);
  }

  Widget _dropProcessPage(TransferJob job) {
    final sending = job.direction == TransferDirection.send;
    final complete = job.state == 'completed';
    final progress = job.bytesTotal > 0
        ? (job.bytesDone / job.bytesTotal).clamp(0.0, 1.0).toDouble()
        : null;
    return Center(
        child: SingleChildScrollView(
      padding: const EdgeInsets.all(28),
      child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 440),
          child: Column(children: [
            if (complete)
              const Icon(Icons.check_circle_rounded,
                  size: 104, color: Color(0xff258374))
            else if (job.terminal)
              const Icon(Icons.error_outline_rounded,
                  size: 88, color: Color(0xff9a4b43))
            else
              SizedBox(
                  width: 148,
                  height: 148,
                  child: Stack(alignment: Alignment.center, children: [
                    SizedBox.expand(
                        child: CircularProgressIndicator(
                            value: progress, strokeWidth: 8)),
                    Text(
                        progress == null ? '…' : '${(progress * 100).round()}%',
                        style: const TextStyle(
                            fontSize: 30, fontWeight: FontWeight.w600)),
                  ])),
            const SizedBox(height: 28),
            Text(
                complete
                    ? (sending ? 'Gửi thành công' : 'Nhận thành công')
                    : job.state == 'saving'
                        ? 'Đang lưu vào thư mục đã chọn'
                        : job.state == 'choosing_directory'
                            ? 'Chọn thư mục để nhận tệp'
                            : job.terminal
                                ? 'Chưa truyền xong'
                                : (sending
                                    ? 'Đang gửi nội dung'
                                    : 'Đang nhận nội dung'),
                textAlign: TextAlign.center,
                style:
                    const TextStyle(fontSize: 28, fontWeight: FontWeight.w600)),
            const SizedBox(height: 12),
            Text(transfers.connection!['name'] as String,
                textAlign: TextAlign.center),
            const SizedBox(height: 12),
            if (job.error != null)
              Text(job.error!, textAlign: TextAlign.center),
            if (!complete && !job.terminal) ...[
              LinearProgressIndicator(value: progress),
              const SizedBox(height: 12),
              Text(
                  '${formatBytes(job.bytesDone)} / ${formatBytes(job.bytesTotal)}'),
              if (job.speed > 0) Text('${formatBytes(job.speed.round())}/s'),
              const SizedBox(height: 20),
              TextButton(
                  onPressed: transfers.cancel,
                  child: const Text('Dừng truyền')),
            ],
            if (complete && !sending && job.destination != null) ...[
              Text(
                  AppPlatform.isAndroid
                      ? 'Đã lưu vào thư mục bạn đã chọn.'
                      : 'Đã lưu tại ${job.destination}',
                  textAlign: TextAlign.center),
              TextButton.icon(
                  icon: const Icon(Icons.folder_open),
                  label: const Text('Mở thư mục đã nhận'),
                  onPressed: () {
                    _successReturn?.cancel();
                    _act(() => _openDirectory(job.destination!));
                  }),
            ],
            if (complete)
              const Text('Đang quay lại màn hình gửi file…')
            else if (job.terminal)
              TextButton(
                  onPressed: () => _navigate(0),
                  child: const Text('Quay lại gửi file')),
          ])),
    ));
  }

  Widget _historyPage() => _column('Lịch sử', [
        if (transfers.history.isEmpty) const Text('Chưa có lịch sử truyền.'),
        for (final entry in transfers.history)
          ListTile(
            contentPadding: EdgeInsets.zero,
            leading: Icon(entry.direction == TransferDirection.send
                ? Icons.north_east
                : Icons.south_west),
            title: Text(stateLabel(entry.state)),
            subtitle: Text(
                '${MaterialLocalizations.of(context).formatShortDate(entry.at)}${entry.peerKind == null ? '' : entry.peerKind == 'croc_original' ? ' · Croc gốc' : entry.peerKind == 'pairing_incomplete' ? ' · Ghép đôi chưa hoàn tất' : ' · Thiết bị đã lưu'}'),
            trailing: Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                Text(formatBytes(entry.bytes)),
                if (entry.destination != null)
                  IconButton(
                    tooltip: AppPlatform.isAndroid
                        ? (entry.destination!.startsWith('content://')
                            ? 'Mở thư mục đã nhận'
                            : 'Xuất tệp đã nhận')
                        : 'Mở thư mục đã nhận',
                    icon: const Icon(Icons.folder_open),
                    onPressed: () =>
                        _act(() => _openDirectory(entry.destination!)),
                  ),
              ],
            ),
          ),
        if (transfers.history.isNotEmpty)
          Align(
            alignment: Alignment.centerLeft,
            child: TextButton(
                onPressed: transfers.clearHistory,
                child: const Text('Xóa lịch sử')),
          ),
      ]);

  Widget _column(String heading, List<Widget> children) =>
      pageColumn(context, heading, children);
}

class SettingsPage extends StatefulWidget {
  const SettingsPage(
      {required this.transfers, required this.onSaved, super.key});
  final Transfers transfers;
  final VoidCallback onSaved;

  @override
  State<SettingsPage> createState() => _SettingsPageState();
}

class _SettingsPageState extends State<SettingsPage> {
  PartialUsage? _partials;
  String? _partialsDirectory;
  bool _partialsBusy = false;
  late final _destination =
      TextEditingController(text: widget.transfers.destination);
  late final _deviceName =
      TextEditingController(text: widget.transfers.deviceName);
  late final _relay = TextEditingController(text: widget.transfers.address);
  late final _password =
      TextEditingController(text: widget.transfers.relayPassword);
  final bool _offline = true;
  late bool _preferWiFiDirect = widget.transfers.preferWiFiDirect;

  Future<void> _managePartials({bool clear = false}) async {
    final directory = _destination.text.trim();
    if (directory.isEmpty) return;
    if (clear) {
      if (_partialsDirectory != directory) {
        ScaffoldMessenger.of(context).showSnackBar(
          const SnackBar(
              content: Text('Hãy kiểm tra dung lượng của thư mục này trước.')),
        );
        return;
      }
      final confirmed = await showDialog<bool>(
        context: context,
        builder: (dialog) => AlertDialog(
          title: const Text('Xóa dữ liệu truyền dở dang?'),
          content: Text('Xóa toàn bộ checkpoint trong $directory '
              '(lần kiểm tra gần nhất: ${formatBytes(_partials!.bytes)}). '
              'Các phiên này sẽ bắt đầu lại khi thử lại.'),
          actions: [
            TextButton(
                onPressed: () => Navigator.pop(dialog, false),
                child: const Text('Giữ lại')),
            FilledButton(
                onPressed: () => Navigator.pop(dialog, true),
                child: const Text('Xóa dữ liệu dở dang')),
          ],
        ),
      );
      if (!mounted || confirmed != true) return;
    }
    setState(() => _partialsBusy = true);
    try {
      final result =
          await widget.transfers.managePartials(directory, clear: clear);
      if (mounted) {
        setState(() {
          _partials = clear ? (sets: 0, files: 0, bytes: 0) : result;
          _partialsDirectory = directory;
        });
      }
    } on Object catch (error) {
      if (mounted) {
        setState(() => _partials = null);
        ScaffoldMessenger.of(context)
            .showSnackBar(SnackBar(content: Text(error.toString())));
      }
    } finally {
      if (mounted) setState(() => _partialsBusy = false);
    }
  }

  @override
  void dispose() {
    _destination.dispose();
    _relay.dispose();
    _deviceName.dispose();
    _password.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => pageColumn(context, 'Cài đặt', [
        TextField(
          controller: _destination,
          readOnly: AppPlatform.isAndroid,
          decoration: InputDecoration(
            labelText: 'Thư mục lưu mặc định',
            helperText:
                'App hỏi khi có tệp gửi đến lần đầu; dùng lại cho các lần sau.',
            suffixIcon: IconButton(
              tooltip: 'Chọn thư mục',
              icon: const Icon(Icons.folder_open),
              onPressed: () async {
                final path = await getDirectoryPath();
                if (mounted && path != null) _destination.text = path;
              },
            ),
          ),
        ),
        const SizedBox(height: 16),
        TextField(
          controller: _deviceName,
          decoration: const InputDecoration(labelText: 'Tên thiết bị Nearby'),
        ),
        const SizedBox(height: 16),
        const ListTile(
          contentPadding: EdgeInsets.zero,
          title: Text('Chỉ dùng mạng nội bộ'),
          subtitle:
              Text('Gửi qua LAN hoặc Wi-Fi Direct. Relay Internet đã tắt.'),
        ),
        SwitchListTile(
          contentPadding: EdgeInsets.zero,
          title: const Text('Ưu tiên Wi-Fi Direct'),
          subtitle:
              const Text('Thử kết nối trực tiếp trước mạng Wi-Fi đang dùng.'),
          value: _preferWiFiDirect,
          onChanged: (value) => setState(() => _preferWiFiDirect = value),
        ),
        const SizedBox(height: 16),
        Align(
          alignment: Alignment.centerLeft,
          child: FilledButton(
            onPressed: () async {
              final directory = _destination.text.trim();
              if (directory.isEmpty) {
                ScaffoldMessenger.of(context).showSnackBar(
                  const SnackBar(content: Text('Hãy chọn thư mục lưu.')),
                );
                return;
              }
              final name = _deviceName.text.trim();
              if (name.isEmpty || utf8.encode(name).length > 48) {
                ScaffoldMessenger.of(context).showSnackBar(
                  const SnackBar(
                      content: Text(
                          'Tên thiết bị phải dài từ 1 đến 48 byte UTF-8.')),
                );
                return;
              }
              await widget.transfers.saveSettings(
                directory,
                _relay.text.trim(),
                _password.text,
                _offline,
                name,
                preferWiFiDirect: _preferWiFiDirect,
              );
              if (mounted) widget.onSaved();
            },
            child: const Text('Lưu cài đặt'),
          ),
        ),
        const SizedBox(height: 24),
        Text('Dữ liệu truyền dở dang',
            style: Theme.of(context).textTheme.titleMedium),
        if (_partials != null)
          Text(
              '${_partials!.sets} phiên · ${_partials!.files} tệp · ${formatBytes(_partials!.bytes)}'),
        if (_partials != null) Text(_partialsDirectory!),
        Align(
          alignment: Alignment.centerLeft,
          child: OutlinedButton(
            onPressed: _partialsBusy ||
                    widget.transfers.busy ||
                    !widget.transfers.ready
                ? null
                : () => _managePartials(),
            child:
                Text(_partialsBusy ? 'Đang xử lý...' : 'Kiểm tra dung lượng'),
          ),
        ),
        if (_partials != null && _partials!.sets > 0)
          Align(
            alignment: Alignment.centerLeft,
            child: TextButton(
              onPressed: _partialsBusy || widget.transfers.busy
                  ? null
                  : () => _managePartials(clear: true),
              child: const Text('Xóa dữ liệu dở dang'),
            ),
          ),
        const SizedBox(height: 24),
        Text('Thiết bị tin cậy',
            style: Theme.of(context).textTheme.titleMedium),
        if (widget.transfers.nearbyCredentialMode == 'private_file')
          const Text('Khóa Nearby được lưu trong thư mục riêng của ứng dụng.'),
        if (widget.transfers.nearbyCredentialMode == 'secret_service')
          const Text('Khóa Nearby được lưu trong Secret Service.'),
        if (widget.transfers.nearbyCredentialMode == 'android_keystore')
          const Text('Khóa Nearby được bảo vệ bằng Android Keystore.'),
        if (widget.transfers.trustedPeers.isEmpty)
          const Text('Chưa có thiết bị tin cậy.'),
        for (final peer in widget.transfers.trustedPeers)
          ListTile(
            contentPadding: EdgeInsets.zero,
            title: Text((peer['name'] as String).isEmpty
                ? 'Thiết bị Nearby'
                : peer['name'] as String),
            subtitle: Text(peer['fingerprint'] as String,
                overflow: TextOverflow.ellipsis),
            trailing: TextButton(
              onPressed: () {
                try {
                  widget.transfers.forgetPeer(peer['fingerprint'] as String);
                } on Object catch (error) {
                  ScaffoldMessenger.of(context)
                      .showSnackBar(SnackBar(content: Text(error.toString())));
                }
              },
              child: const Text('Quên'),
            ),
          ),
      ]);
}

Widget pageColumn(BuildContext context, String heading, List<Widget> children) {
  return SingleChildScrollView(
    padding: const EdgeInsets.all(32),
    child: Align(
      alignment: Alignment.topCenter,
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 590),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(heading, style: Theme.of(context).textTheme.headlineMedium),
            const SizedBox(height: 24),
            ...children,
          ],
        ),
      ),
    ),
  );
}

String stateLabel(String state) => switch (state) {
      'preparing' => 'Đang chuẩn bị',
      'awaiting_peer' => 'Đang chờ người nhận',
      'connecting' => 'Đang kết nối',
      'awaiting_acceptance' => 'Đang chờ xác nhận',
      'transferring' => 'Đang truyền',
      'completed' => 'Hoàn tất',
      'failed' => 'Truyền thất bại',
      'cancelled' => 'Đã hủy',
      _ => state,
    };

String formatBytes(int bytes) {
  if (bytes < 1024) return '$bytes B';
  if (bytes < 1024 * 1024) return '${(bytes / 1024).toStringAsFixed(1)} KiB';
  return '${(bytes / (1024 * 1024)).toStringAsFixed(1)} MiB';
}

String formatRemaining(Duration duration) {
  if (duration.inSeconds < 60) return '${duration.inSeconds} giây';
  if (duration.inMinutes < 60) return '${duration.inMinutes} phút';
  return '${duration.inHours} giờ ${duration.inMinutes.remainder(60)} phút';
}

class _Dots extends CustomPainter {
  const _Dots();

  @override
  void paint(Canvas canvas, Size size) {
    final center = size.center(Offset.zero);
    final random = math.Random(26);
    final paint = Paint();
    for (var ring = 0; ring < 6; ring++) {
      final count = 14 + ring * 6;
      final distance = 48.0 + ring * 11;
      for (var i = 0; i < count; i++) {
        final angle = 2 * math.pi * (i + random.nextDouble() * 0.5) / count;
        final point = center +
            Offset(
                math.cos(angle) * distance * 1.3, math.sin(angle) * distance);
        paint.color = Color.fromARGB(35 + random.nextInt(118), 32, 39, 33);
        canvas.drawCircle(point, 0.65 + random.nextDouble() * 2.4, paint);
      }
    }
  }

  @override
  bool shouldRepaint(_Dots oldDelegate) => false;
}

class _PairingDialog extends StatefulWidget {
  const _PairingDialog(
      {super.key,
      required this.request,
      required this.onCancel,
      required this.onCode});
  final Map<String, dynamic> request;
  final VoidCallback onCancel;
  final bool Function(String) onCode;
  @override
  State<_PairingDialog> createState() => _PairingDialogState();
}

class _PairingDialogState extends State<_PairingDialog> {
  final _code = TextEditingController();
  String? _error;
  bool _submitted = false;
  @override
  void dispose() {
    _code.dispose();
    super.dispose();
  }

  void _submit() {
    if (_submitted) return;
    if (widget.onCode(_code.text)) {
      setState(() => _submitted = true);
    } else {
      setState(() => _error = 'Nhập đủ ba từ tiếng Anh từ thiết bị kia.');
    }
  }

  @override
  Widget build(BuildContext context) {
    final display = widget.request['kind'] == 'pairing_display';
    return AlertDialog(
      constraints: const BoxConstraints(maxWidth: 440),
      scrollable: true,
      title: Text(display ? 'Mã kết nối' : 'Nhập mã kết nối'),
      content: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          mainAxisSize: MainAxisSize.min,
          children: [
            Text(display
                ? 'Nhập mã này trên ${widget.request['name']} để kết nối.'
                : 'Nhập mã ba từ đang hiện trên ${widget.request['name']}.'),
            const SizedBox(height: 16),
            if (display)
              SelectableText(widget.request['code_phrase'] as String,
                  style: Theme.of(context).textTheme.titleLarge)
            else
              TextField(
                  controller: _code,
                  enabled: !_submitted,
                  autofocus: true,
                  textInputAction: TextInputAction.done,
                  autocorrect: false,
                  enableSuggestions: false,
                  textCapitalization: TextCapitalization.none,
                  decoration: InputDecoration(
                      labelText: 'Mã ba từ',
                      hintText: 'word-word-word',
                      errorText: _error),
                  onSubmitted: (_) => _submit()),
            const SizedBox(height: 16),
            Text(display
                ? 'Đang chờ thiết bị kia nhập mã…'
                : 'Sai mã sẽ ngắt kết nối. Mã chỉ dùng cho phiên này.'),
          ]),
      actions: [
        TextButton(onPressed: widget.onCancel, child: const Text('Hủy')),
        if (!display)
          FilledButton(
              onPressed: _submitted ? null : _submit,
              child: const Text('Xác nhận')),
      ],
    );
  }
}
