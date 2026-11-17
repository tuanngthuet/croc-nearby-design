import 'package:file_picker/file_picker.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:open_filex/open_filex.dart';
import 'package:path/path.dart' as p;

import '../../core/models/transfer_models.dart';
import '../../core/state/transfer_providers.dart';
import '../../core/utils/formatters.dart';
import 'qr_matrix_widget.dart';

class CodeTransferScreen extends ConsumerStatefulWidget {
  const CodeTransferScreen({super.key});

  @override
  ConsumerState<CodeTransferScreen> createState() => _CodeTransferScreenState();
}

class _CodeTransferScreenState extends ConsumerState<CodeTransferScreen> {
  bool _isSendMode = true;
  bool _isTextMode = false;
  bool _zipFolder = false;

  final List<String> _selectedPaths = [];
  final _textController = TextEditingController();
  final _customSendCodeController = TextEditingController();
  final _receiveCodeController = TextEditingController();
  final _receiveDirController = TextEditingController();

  @override
  void dispose() {
    _textController.dispose();
    _customSendCodeController.dispose();
    _receiveCodeController.dispose();
    _receiveDirController.dispose();
    super.dispose();
  }

  Future<void> _pickFiles() async {
    final result = await FilePicker.platform.pickFiles(allowMultiple: true);
    if (result == null) return;
    setState(() {
      for (final path in result.paths.whereType<String>()) {
        if (!_selectedPaths.contains(path)) {
          _selectedPaths.add(path);
        }
      }
    });
  }

  Future<void> _pickFolder() async {
    final dir = await FilePicker.platform.getDirectoryPath();
    if (dir == null) return;
    setState(() {
      if (!_selectedPaths.contains(dir)) {
        _selectedPaths.add(dir);
      }
    });
  }

  Future<void> _pickReceiveDir() async {
    final dir = await FilePicker.platform.getDirectoryPath();
    if (dir == null) return;
    setState(() {
      _receiveDirController.text = dir;
    });
  }

  @override
  Widget build(BuildContext context) {
    final transferState = ref.watch(transferControllerProvider);
    final settings = ref.watch(settingsProvider);
    final active = transferState.activeTask;
    final busy = active != null && !active.state.isTerminal;

    if (_receiveDirController.text.isEmpty && settings.defaultSaveDir.isNotEmpty) {
      _receiveDirController.text = settings.defaultSaveDir;
    }

    return ListView(
      padding: const EdgeInsets.all(20),
      children: [
        SegmentedButton<bool>(
          segments: const [
            ButtonSegment(
              value: true,
              icon: Icon(Icons.upload_rounded),
              label: Text('Gửi bằng mã'),
            ),
            ButtonSegment(
              value: false,
              icon: Icon(Icons.download_rounded),
              label: Text('Nhận bằng mã'),
            ),
          ],
          selected: {_isSendMode},
          onSelectionChanged: (s) => setState(() => _isSendMode = s.first),
        ),
        const SizedBox(height: 16),
        if (transferState.uiError != null)
          Card(
            color: Theme.of(context).colorScheme.errorContainer,
            child: ListTile(
              leading: Icon(
                Icons.error_outline,
                color: Theme.of(context).colorScheme.onErrorContainer,
              ),
              title: Text(
                transferState.uiError!,
                style: TextStyle(
                  color: Theme.of(context).colorScheme.onErrorContainer,
                ),
              ),
              trailing: IconButton(
                icon: const Icon(Icons.close),
                onPressed: () =>
                    ref.read(transferControllerProvider.notifier).clearError(),
              ),
            ),
          ),
        if (_isSendMode)
          _buildSendCard(context, busy)
        else
          _buildReceiveCard(context, busy),
        if (active != null) ...[
          const SizedBox(height: 16),
          _ActiveTransferCard(task: active),
        ],
      ],
    );
  }

  Widget _buildSendCard(BuildContext context, bool busy) {
    return Card(
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Text('Nội dung gửi', style: Theme.of(context).textTheme.titleMedium),
                const Spacer(),
                ChoiceChip(
                  label: const Text('Tệp / Thư mục'),
                  selected: !_isTextMode,
                  onSelected: busy ? null : (_) => setState(() => _isTextMode = false),
                ),
                const SizedBox(width: 8),
                ChoiceChip(
                  label: const Text('Văn bản'),
                  selected: _isTextMode,
                  onSelected: busy ? null : (_) => setState(() => _isTextMode = true),
                ),
              ],
            ),
            const SizedBox(height: 12),
            if (!_isTextMode) ...[
              Wrap(
                spacing: 8,
                runSpacing: 8,
                children: [
                  FilledButton.tonalIcon(
                    onPressed: busy ? null : _pickFiles,
                    icon: const Icon(Icons.attach_file),
                    label: const Text('Chọn tệp'),
                  ),
                  FilledButton.tonalIcon(
                    onPressed: busy ? null : _pickFolder,
                    icon: const Icon(Icons.folder_open),
                    label: const Text('Chọn thư mục'),
                  ),
                  if (_selectedPaths.isNotEmpty)
                    TextButton.icon(
                      onPressed: busy
                          ? null
                          : () => setState(() => _selectedPaths.clear()),
                      icon: const Icon(Icons.clear_all),
                      label: const Text('Xóa danh sách'),
                    ),
                ],
              ),
              const SizedBox(height: 8),
              if (_selectedPaths.isEmpty)
                const Text('Chưa chọn tệp hoặc thư mục nào.')
              else
                ..._selectedPaths.map(
                  (path) => ListTile(
                    dense: true,
                    contentPadding: EdgeInsets.zero,
                    leading: const Icon(Icons.insert_drive_file_outlined),
                    title: Text(p.basename(path)),
                    subtitle: Text(path, maxLines: 1, overflow: TextOverflow.ellipsis),
                    trailing: IconButton(
                      icon: const Icon(Icons.close, size: 18),
                      onPressed: busy
                          ? null
                          : () => setState(() => _selectedPaths.remove(path)),
                    ),
                  ),
                ),
              CheckboxListTile(
                contentPadding: EdgeInsets.zero,
                value: _zipFolder,
                onChanged: busy
                    ? null
                    : (v) => setState(() => _zipFolder = v ?? false),
                title: const Text('Nén thư mục thành .zip trước khi gửi'),
              ),
            ] else ...[
              TextField(
                controller: _textController,
                enabled: !busy,
                maxLines: 5,
                decoration: const InputDecoration(
                  border: OutlineInputBorder(),
                  labelText: 'Văn bản cần gửi (tối đa 1 MiB)',
                  hintText: 'Nhập hoặc dán nội dung...',
                ),
              ),
              const SizedBox(height: 12),
            ],
            TextField(
              controller: _customSendCodeController,
              enabled: !busy,
              decoration: const InputDecoration(
                border: OutlineInputBorder(),
                labelText: 'Mã nhận tùy chọn (để trống để tự tạo)',
                hintText: 'VD: 4321-alpha-bravo',
              ),
            ),
            const SizedBox(height: 16),
            SizedBox(
              width: double.infinity,
              child: FilledButton.icon(
                onPressed: busy
                    ? null
                    : () {
                        final ctrl =
                            ref.read(transferControllerProvider.notifier);
                        if (_isTextMode) {
                          ctrl.sendText(
                            _textController.text,
                            customCode: _customSendCodeController.text,
                          );
                        } else {
                          ctrl.sendFiles(
                            List.of(_selectedPaths),
                            customCode: _customSendCodeController.text,
                            zipFolder: _zipFolder,
                          );
                        }
                      },
                icon: const Icon(Icons.send_rounded),
                label: const Text('Bắt đầu gửi'),
              ),
            ),
          ],
        ),
      ),
    );
  }

  Widget _buildReceiveCard(BuildContext context, bool busy) {
    return Card(
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text('Nhận qua mã croc',
                style: Theme.of(context).textTheme.titleMedium),
            const SizedBox(height: 12),
            TextField(
              controller: _receiveCodeController,
              enabled: !busy,
              decoration: const InputDecoration(
                border: OutlineInputBorder(),
                labelText: 'Mã nhận',
                hintText: 'Nhập mã từ người gửi (tương thích croc CLI)',
              ),
            ),
            const SizedBox(height: 12),
            Row(
              children: [
                Expanded(
                  child: TextField(
                    controller: _receiveDirController,
                    enabled: !busy,
                    decoration: const InputDecoration(
                      border: OutlineInputBorder(),
                      labelText: 'Thư mục lưu',
                    ),
                  ),
                ),
                const SizedBox(width: 8),
                IconButton.filledTonal(
                  onPressed: busy ? null : _pickReceiveDir,
                  icon: const Icon(Icons.folder_open),
                  tooltip: 'Chọn thư mục',
                ),
              ],
            ),
            const SizedBox(height: 16),
            SizedBox(
              width: double.infinity,
              child: FilledButton.icon(
                onPressed: busy
                    ? null
                    : () {
                        ref
                            .read(transferControllerProvider.notifier)
                            .receiveByCode(
                              _receiveCodeController.text,
                              outputDir: _receiveDirController.text,
                            );
                      },
                icon: const Icon(Icons.download_rounded),
                label: const Text('Nhận'),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _ActiveTransferCard extends ConsumerWidget {
  final TransferTask task;

  const _ActiveTransferCard({required this.task});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final isSend = task.direction == TaskDirection.send;

    return Card(
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Icon(isSend ? Icons.upload : Icons.download),
                const SizedBox(width: 8),
                Text(
                  formatTaskStateLabel(task.state.name),
                  style: Theme.of(context).textTheme.titleMedium,
                ),
                const Spacer(),
                Chip(label: Text(task.route)),
              ],
            ),
            if (task.statusNotice != null && !task.state.isTerminal) ...[
              const SizedBox(height: 8),
              Text(
                'Trạng thái: ${task.statusNotice}',
                style: Theme.of(context).textTheme.bodySmall,
              ),
            ],
            if (isSend &&
                task.codePhrase != null &&
                task.codePhrase!.isNotEmpty) ...[
              const SizedBox(height: 12),
              Row(
                children: [
                  Expanded(
                    child: SelectableText(
                      task.codePhrase!,
                      style: Theme.of(context).textTheme.titleLarge?.copyWith(
                            fontFamily: 'monospace',
                            fontWeight: FontWeight.bold,
                          ),
                    ),
                  ),
                  FilledButton.tonalIcon(
                    onPressed: () {
                      Clipboard.setData(ClipboardData(text: task.codePhrase!));
                      ScaffoldMessenger.of(context).showSnackBar(
                        const SnackBar(content: Text('Đã sao chép mã nhận')),
                      );
                    },
                    icon: const Icon(Icons.copy),
                    label: const Text('Sao chép'),
                  ),
                ],
              ),
              if (task.qrMatrix != null) ...[
                const SizedBox(height: 12),
                Center(child: QrMatrixWidget(matrix: task.qrMatrix!)),
              ],
            ],
            const SizedBox(height: 12),
            if (!task.state.isTerminal)
              LinearProgressIndicator(
                value: task.bytesTotal > 0 ? task.progressRatio : null,
              )
            else if (task.state == TaskState.completed)
              const LinearProgressIndicator(value: 1),
            const SizedBox(height: 8),
            Row(
              mainAxisAlignment: MainAxisAlignment.spaceBetween,
              children: [
                Text(
                  '${formatBytes(task.bytesTransferred)} / ${formatBytes(task.bytesTotal)}',
                ),
                if (task.speedBytesPerSec > 0 && !task.state.isTerminal)
                  Text(formatSpeed(task.speedBytesPerSec)),
              ],
            ),
            if (task.currentFile.isNotEmpty) ...[
              const SizedBox(height: 4),
              Text(
                'Tệp: ${task.currentFile} (${task.currentFileIndex}/${task.totalFiles})',
                style: Theme.of(context).textTheme.bodySmall,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
              ),
            ],
            if (task.receivedText != null && task.receivedText!.isNotEmpty) ...[
              const SizedBox(height: 12),
              Container(
                width: double.infinity,
                padding: const EdgeInsets.all(12),
                decoration: BoxDecoration(
                  color: Theme.of(context).colorScheme.surfaceContainerHighest,
                  borderRadius: BorderRadius.circular(8),
                ),
                child: SelectableText(task.receivedText!),
              ),
              const SizedBox(height: 8),
              FilledButton.tonalIcon(
                onPressed: () {
                  Clipboard.setData(ClipboardData(text: task.receivedText!));
                  ScaffoldMessenger.of(context).showSnackBar(
                    const SnackBar(content: Text('Đã sao chép văn bản')),
                  );
                },
                icon: const Icon(Icons.copy),
                label: const Text('Sao chép văn bản'),
              ),
            ],
            if (task.error != null) ...[
              const SizedBox(height: 12),
              Text(
                task.error!.localizedHint,
                style: TextStyle(color: Theme.of(context).colorScheme.error),
              ),
            ],
            const SizedBox(height: 12),
            Row(
              mainAxisAlignment: MainAxisAlignment.end,
              children: [
                if (!task.state.isTerminal)
                  OutlinedButton.icon(
                    onPressed: () => ref
                        .read(transferControllerProvider.notifier)
                        .cancelActive(),
                    icon: const Icon(Icons.cancel_outlined),
                    label: const Text('Hủy'),
                  ),
                if (task.state == TaskState.failed ||
                    task.state == TaskState.cancelled)
                  FilledButton.tonalIcon(
                    onPressed: () => ref
                        .read(transferControllerProvider.notifier)
                        .retryTask(task),
                    icon: const Icon(Icons.refresh),
                    label: const Text('Thử lại'),
                  ),
                if (task.state == TaskState.completed &&
                    !isSend &&
                    task.destinationDir != null &&
                    task.destinationDir!.isNotEmpty) ...[
                  FilledButton.tonalIcon(
                    onPressed: () => OpenFilex.open(task.destinationDir!),
                    icon: const Icon(Icons.folder_open),
                    label: const Text('Mở thư mục'),
                  ),
                  const SizedBox(width: 8),
                ],
                if (task.state == TaskState.completed)
                  FilledButton.icon(
                    style: FilledButton.styleFrom(
                      backgroundColor: Colors.green,
                      foregroundColor: Colors.white,
                    ),
                    onPressed: () => ref
                        .read(transferControllerProvider.notifier)
                        .dismissActiveTask(),
                    icon: const Icon(Icons.check_circle_outline),
                    label: const Text('Hoàn tất'),
                  ),
              ],
            ),
          ],
        ),
      ),
    );
  }
}
