import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:open_filex/open_filex.dart';

import '../../core/models/transfer_models.dart';
import '../../core/state/transfer_providers.dart';
import '../../core/utils/formatters.dart';

class HistoryScreen extends ConsumerWidget {
  const HistoryScreen({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final entries = ref.watch(historyProvider);

    return Column(
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(16, 12, 16, 4),
          child: Row(
            children: [
              Text('Lịch sử truyền',
                  style: Theme.of(context).textTheme.titleMedium),
              const Spacer(),
              if (entries.isNotEmpty)
                TextButton.icon(
                  onPressed: () =>
                      ref.read(historyProvider.notifier).clearAll(),
                  icon: const Icon(Icons.delete_outline),
                  label: const Text('Xóa lịch sử'),
                ),
            ],
          ),
        ),
        const Divider(height: 1),
        Expanded(
          child: entries.isEmpty
              ? const Center(child: Text('Chưa có lịch sử truyền nào.'))
              : ListView.builder(
                  itemCount: entries.length,
                  itemBuilder: (context, index) {
                    final e = entries[index];
                    final isSend = e.direction == TaskDirection.send;
                    return ListTile(
                      leading: Icon(
                        isSend ? Icons.upload_rounded : Icons.download_rounded,
                      ),
                      title: Text(e.summaryLabel ?? e.transferId),
                      subtitle: Text(
                        '${formatTaskStateLabel(e.result.name)} • ${formatBytes(e.bytesTotal)} • ${e.route}',
                      ),
                      trailing: (!isSend &&
                              e.destinationDir != null &&
                              e.destinationDir!.isNotEmpty)
                          ? IconButton(
                              icon: const Icon(Icons.folder_open),
                              tooltip: 'Mở vị trí lưu',
                              onPressed: () => OpenFilex.open(e.destinationDir!),
                            )
                          : null,
                    );
                  },
                ),
        ),
      ],
    );
  }
}
