import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/models/transfer_models.dart';
import '../../core/state/transfer_providers.dart';
import '../../core/utils/formatters.dart';

class TasksScreen extends ConsumerWidget {
  const TasksScreen({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final tasks = ref.watch(transferControllerProvider).recentTasks;
    if (tasks.isEmpty) {
      return const Center(
        child: Text('Chưa có tác vụ nào trong phiên hiện tại.'),
      );
    }

    return ListView.separated(
      padding: const EdgeInsets.all(16),
      itemCount: tasks.length,
      separatorBuilder: (_, __) => const SizedBox(height: 8),
      itemBuilder: (context, index) {
        final task = tasks[index];
        final isSend = task.direction == TaskDirection.send;
        return Card(
          child: Padding(
            padding: const EdgeInsets.all(14),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  children: [
                    Icon(isSend ? Icons.upload_rounded : Icons.download_rounded),
                    const SizedBox(width: 8),
                    Expanded(
                      child: Text(
                        '${isSend ? "Gửi" : "Nhận"} • ${formatTaskStateLabel(task.state.name)}',
                        style: Theme.of(context).textTheme.titleSmall,
                      ),
                    ),
                    Chip(label: Text(task.route)),
                  ],
                ),
                const SizedBox(height: 8),
                LinearProgressIndicator(
                  value: task.state == TaskState.completed
                      ? 1
                      : (task.bytesTotal > 0 ? task.progressRatio : null),
                ),
                const SizedBox(height: 6),
                Row(
                  mainAxisAlignment: MainAxisAlignment.spaceBetween,
                  children: [
                    Text(
                      '${formatBytes(task.bytesTransferred)} / ${formatBytes(task.bytesTotal)}',
                    ),
                    if (!task.state.isTerminal && task.speedBytesPerSec > 0)
                      Text(formatSpeed(task.speedBytesPerSec)),
                  ],
                ),
                if (task.error != null) ...[
                  const SizedBox(height: 6),
                  Text(
                    task.error!.localizedHint,
                    style: TextStyle(color: Theme.of(context).colorScheme.error),
                  ),
                ],
                const SizedBox(height: 8),
                Row(
                  mainAxisAlignment: MainAxisAlignment.end,
                  children: [
                    if (!task.state.isTerminal)
                      OutlinedButton(
                        onPressed: () => ref
                            .read(transferControllerProvider.notifier)
                            .cancelActive(),
                        child: const Text('Hủy'),
                      ),
                    if (task.state == TaskState.failed ||
                        task.state == TaskState.cancelled)
                      FilledButton.tonal(
                        onPressed: () => ref
                            .read(transferControllerProvider.notifier)
                            .retryTask(task),
                        child: const Text('Thử lại'),
                      ),
                  ],
                ),
              ],
            ),
          ),
        );
      },
    );
  }
}
