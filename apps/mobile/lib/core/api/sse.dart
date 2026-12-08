import 'dart:async';
import 'dart:convert';

/// One server-sent event: its name (`message` when the server gave none) and its data lines joined by newlines.
class SseEvent {
  const SseEvent(this.event, this.data);

  final String event;
  final String data;

  @override
  String toString() => 'SseEvent($event, ${data.length} bytes)';
}

/// Reads a `text/event-stream` body into events, as the HTML standard describes: `event:` and `data:` fields, a blank
/// line ends an event, lines starting with `:` are comments (the server's heartbeat), `id:` and `retry:` are ignored
/// (the app decides when to reconnect). [onActivity] is told about every line, comments included, so a watchdog can
/// tell a quiet stream from a dead one.
StreamTransformer<List<int>, SseEvent> sseDecoder({void Function()? onActivity}) =>
    StreamTransformer<List<int>, SseEvent>.fromBind((bytes) async* {
      var event = '';
      final data = <String>[];
      await for (final raw in bytes.transform(utf8.decoder).transform(const LineSplitter())) {
        onActivity?.call();
        final line = raw.endsWith('\r') ? raw.substring(0, raw.length - 1) : raw;
        if (line.isEmpty) {
          if (data.isNotEmpty) yield SseEvent(event.isEmpty ? 'message' : event, data.join('\n'));
          event = '';
          data.clear();
          continue;
        }
        if (line.startsWith(':')) continue;
        final colon = line.indexOf(':');
        final field = colon < 0 ? line : line.substring(0, colon);
        var value = colon < 0 ? '' : line.substring(colon + 1);
        if (value.startsWith(' ')) value = value.substring(1);
        switch (field) {
          case 'event':
            event = value;
          case 'data':
            data.add(value);
        }
      }
    });
