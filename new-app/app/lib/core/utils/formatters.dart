String formatBytes(int bytes) {
  if (bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  var value = bytes.toDouble();
  var idx = 0;
  while (value >= 1024 && idx < units.length - 1) {
    value /= 1024;
    idx++;
  }
  return '${value.toStringAsFixed(idx == 0 ? 0 : 1)} ${units[idx]}';
}

String formatSpeed(double bps) {
  if (bps <= 0) return '0 B/s';
  return '${formatBytes(bps.round())}/s';
}

String formatTaskStateLabel(String stateName) {
  return switch (stateName) {
    'queued' => 'Đang xếp hàng',
    'preparing' => 'Đang chuẩn bị',
    'awaitingPeer' => 'Đang chờ người nhận',
    'awaitingAcceptance' => 'Đang chờ chấp nhận',
    'connecting' => 'Đang kết nối',
    'transferring' => 'Đang truyền',
    'verifying' => 'Đang xác minh',
    'completed' => 'Hoàn tất',
    'rejected' => 'Bị từ chối',
    'cancelled' => 'Đã hủy',
    'failed' => 'Thất bại',
    _ => stateName,
  };
}
