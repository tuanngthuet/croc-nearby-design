import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import 'main.dart' show formatBytes, stateLabel;
import 'platform_files.dart';
import 'transfers.dart';

class CrocCodeTransferDialog extends StatefulWidget {
  const CrocCodeTransferDialog(
      {required this.transfers, required this.receive, super.key});

  final Transfers transfers;
  final bool receive;

  @override
  State<CrocCodeTransferDialog> createState() => _CrocCodeTransferDialogState();
}

class _CrocCodeTransferDialogState extends State<CrocCodeTransferDialog> {
  final _code = TextEditingController();
  List<String> _paths = [];
  String? _attempt;
  String? _error;
  bool _working = false;

  Transfers get transfers => widget.transfers;
  TransferJob? get _job {
    final job = transfers.job;
    return job?.attemptId == _attempt && job?.route == 'croc_code' ? job : null;
  }

  @override
  void initState() {
    super.initState();
    final job = transfers.job;
    if (job?.route == 'croc_code' &&
        job!.direction ==
            (widget.receive
                ? TransferDirection.receive
                : TransferDirection.send) &&
        !job.terminal) {
      _attempt = job.attemptId;
      _code.text = job.request['code'] as String? ?? '';
      _paths = (job.request['paths'] as List?)?.cast<String>() ?? [];
    }
    transfers.addListener(_changed);
  }

  void _changed() {
    if (mounted) setState(() {});
  }

  @override
  void dispose() {
    transfers.removeListener(_changed);
    _code.dispose();
    super.dispose();
  }

  Future<void> _act(Future<void> Function() action) async {
    if (_working) return;
    setState(() {
      _working = true;
      _error = null;
    });
    try {
      await action();
    } on Object catch (error) {
      if (mounted) _error = '$error';
    } finally {
      if (mounted) setState(() => _working = false);
    }
  }

  Future<void> _pick() => _act(() async {
        final files = await openFiles();
        if (mounted && files.isNotEmpty) {
          setState(() => _paths = files.map((file) => file.path).toList());
        }
      });

  Future<void> _start() => _act(() async {
        final previous = transfers.job?.attemptId;
        if (widget.receive) {
          await transfers.receive(_code.text.trim(), transfers.destination);
        } else {
          transfers.send(paths: _paths);
        }
        if (mounted && transfers.job?.attemptId != previous) {
          setState(() => _attempt = transfers.job?.attemptId);
        }
      });

  Widget _selection() => Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          if (widget.receive) ...[
            const Text('Nhập mã do người gửi cung cấp.'),
            const SizedBox(height: 16),
            TextField(
              controller: _code,
              autofocus: true,
              enabled: !_working,
              autocorrect: false,
              enableSuggestions: false,
              decoration: const InputDecoration(
                  labelText: 'Mã nhận', hintText: 'word-word-word'),
              onChanged: (_) => setState(() {}),
              onSubmitted: (_) {
                if (_canStart) _start();
              },
            ),
            const SizedBox(height: 12),
            Text(transfers.preferences.getBool('receive_directory_selected') ==
                    true
                ? 'Tệp được lưu vào thư mục nhận đã chọn.'
                : 'Bạn sẽ chọn thư mục lưu ở lần nhận đầu tiên.'),
          ] else ...[
            const Text('Chọn tệp, sau đó nhấn Gửi để tạo mã ba từ.'),
            const SizedBox(height: 16),
            for (final path in _paths)
              ListTile(
                contentPadding: EdgeInsets.zero,
                leading: const Icon(Icons.insert_drive_file_outlined),
                title: Text(path.replaceAll('\\', '/').split('/').last,
                    maxLines: 2, overflow: TextOverflow.ellipsis),
              ),
            OutlinedButton.icon(
              onPressed: _working ? null : _pick,
              icon: const Icon(Icons.attach_file),
              label: Text(_paths.isEmpty ? 'Chọn file' : 'Chọn lại file'),
            ),
          ],
          const SizedBox(height: 12),
          Text('Dùng được với Croc gốc.',
              style: Theme.of(context).textTheme.bodySmall),
        ],
      );

  bool get _canStart =>
      !_working &&
      transfers.ready &&
      !transfers.busy &&
      (widget.receive ? _code.text.trim().isNotEmpty : _paths.isNotEmpty);

  Widget _progress(TransferJob job) {
    final consent = job.consent;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        if (!widget.receive && job.code != null) ...[
          const Text('Gửi mã này cho người nhận.'),
          const SizedBox(height: 12),
          SelectableText(job.code!,
              style: Theme.of(context)
                  .textTheme
                  .headlineSmall
                  ?.copyWith(fontWeight: FontWeight.w600)),
          Align(
            alignment: Alignment.centerLeft,
            child: TextButton.icon(
              onPressed: () => _act(() async {
                await Clipboard.setData(ClipboardData(text: job.code!));
              }),
              icon: const Icon(Icons.copy_outlined),
              label: const Text('Sao chép mã'),
            ),
          ),
          const SizedBox(height: 12),
        ],
        Row(children: [
          if (job.state == 'completed') ...[
            const Icon(Icons.check_circle_outline, color: Color(0xff417550)),
            const SizedBox(width: 8),
          ],
          Expanded(child: Text(stateLabel(job.state))),
        ]),
        if (!job.terminal) ...[
          const SizedBox(height: 12),
          LinearProgressIndicator(
              value: job.bytesTotal > 0
                  ? (job.bytesDone / job.bytesTotal).clamp(0.0, 1.0)
                  : null),
        ],
        if (job.bytesTotal > 0) ...[
          const SizedBox(height: 8),
          Text(
              '${formatBytes(job.bytesDone)} / ${formatBytes(job.bytesTotal)}'),
        ],
        if (consent != null) ...[
          const SizedBox(height: 16),
          Text(consent['kind'] == 'overwrite'
              ? 'Thay thế tệp ${consent['name']}?'
              : consent['text'] == true
                  ? 'Nhận văn bản từ người gửi?'
                  : 'Nhận ${consent['files_count'] ?? 0} tệp và '
                      '${consent['folder_count'] ?? 0} thư mục?'),
          const SizedBox(height: 8),
          Wrap(spacing: 8, children: [
            TextButton(
                onPressed: () => transfers.respond(false),
                child: const Text('Từ chối')),
            FilledButton(
                onPressed: () => transfers.respond(true),
                child: const Text('Đồng ý')),
          ]),
        ],
        if (job.error != null) ...[
          const SizedBox(height: 12),
          SelectableText(job.error!,
              style: TextStyle(color: Theme.of(context).colorScheme.error)),
        ],
        if (job.state == 'completed' && job.destination != null) ...[
          const SizedBox(height: 12),
          TextButton.icon(
              onPressed: () =>
                  _act(() => AppPlatform.openFolder(job.destination!)),
              icon: const Icon(Icons.folder_open_outlined),
              label: const Text('Mở thư mục đã nhận')),
        ],
      ],
    );
  }

  @override
  Widget build(BuildContext context) {
    final job = _job;
    return PopScope(
      canPop: !_working,
      child: AlertDialog(
        scrollable: true,
        title: Text(widget.receive ? 'Nhận file' : 'Gửi file'),
        content: SizedBox(
          width: 420,
          child: Column(mainAxisSize: MainAxisSize.min, children: [
            job == null ? _selection() : _progress(job),
            if (_working) ...[
              const SizedBox(height: 12),
              const LinearProgressIndicator(),
            ],
            if (_error != null) ...[
              const SizedBox(height: 12),
              Text(_error!,
                  style: TextStyle(color: Theme.of(context).colorScheme.error)),
            ],
          ]),
        ),
        actions: [
          TextButton(
              onPressed: _working ? null : () => Navigator.pop(context),
              child: const Text('Đóng')),
          if (job != null && !job.terminal)
            OutlinedButton(
                onPressed: transfers.cancel, child: const Text('Hủy truyền')),
          if (job == null)
            FilledButton(
                onPressed: _canStart ? _start : null,
                child: Text(widget.receive ? 'Nhận' : 'Gửi')),
          if (job != null && job.terminal && job.state != 'completed')
            FilledButton(
                onPressed: _canStart ? _start : null,
                child: const Text('Thử lại')),
        ],
      ),
    );
  }
}
