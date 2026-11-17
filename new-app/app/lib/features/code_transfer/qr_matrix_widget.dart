import 'package:flutter/material.dart';

import '../../core/models/transfer_models.dart';

class QrMatrixWidget extends StatelessWidget {
  final QrMatrix matrix;
  final double dimension;

  const QrMatrixWidget({
    super.key,
    required this.matrix,
    this.dimension = 180,
  });

  @override
  Widget build(BuildContext context) {
    return Container(
      width: dimension,
      height: dimension,
      decoration: BoxDecoration(
        color: Colors.white,
        borderRadius: BorderRadius.circular(12),
        border: Border.all(color: Theme.of(context).dividerColor),
      ),
      padding: const EdgeInsets.all(8),
      child: CustomPaint(
        painter: _QrPainter(matrix),
      ),
    );
  }
}

class _QrPainter extends CustomPainter {
  final QrMatrix matrix;

  _QrPainter(this.matrix);

  @override
  void paint(Canvas canvas, Size size) {
    final n = matrix.size;
    if (n <= 0 || matrix.modules.length < n * n) return;
    final cell = size.width / n;
    final paint = Paint()..color = Colors.black;

    for (var y = 0; y < n; y++) {
      final rowOffset = y * n;
      for (var x = 0; x < n; x++) {
        if (matrix.modules.codeUnitAt(rowOffset + x) == 49 /* '1' */) {
          canvas.drawRect(
            Rect.fromLTWH(x * cell, y * cell, cell + 0.3, cell + 0.3),
            paint,
          );
        }
      }
    }
  }

  @override
  bool shouldRepaint(covariant _QrPainter oldDelegate) =>
      oldDelegate.matrix.modules != matrix.modules;
}
