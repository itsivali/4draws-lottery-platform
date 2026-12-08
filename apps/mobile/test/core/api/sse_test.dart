import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:lottery_mobile/core/api/sse.dart';

Future<List<SseEvent>> decode(List<String> chunks, {void Function()? onActivity}) =>
    Stream<List<int>>.fromIterable(chunks.map(utf8.encode)).transform(sseDecoder(onActivity: onActivity)).toList();

void main() {
  test('reads named events, skips comments and joins data lines', () async {
    final events = await decode([
      'retry: 3000\n\n',
      'event: payment\ndata: {"id":"p-1"}\n\n',
      ': ping\n\n',
      'event: ready\ndata: {}\n\n',
      'data: line one\ndata: line two\n\n',
    ]);
    expect(events.map((e) => '${e.event}|${e.data}'), [
      'payment|{"id":"p-1"}',
      'ready|{}',
      'message|line one\nline two',
    ]);
  });

  test('an event split across chunks, CRLF line ends and a field without a space all read', () async {
    final events = await decode(['event: pay', 'ment\r\ndata:{"id"', ':"p-2"}\r\n', '\r\n']);
    expect(events.single.event, 'payment');
    expect(events.single.data, '{"id":"p-2"}');
  });

  test('an event the stream ended before finishing is not delivered', () async {
    expect(await decode(['event: payment\ndata: {"id":"p-3"}\n']), isEmpty);
  });

  test('every line counts as activity, heartbeats included', () async {
    var lines = 0;
    await decode([': ping\n\n', ': ping\n\n'], onActivity: () => lines++);
    expect(lines, 4);
  });
}
