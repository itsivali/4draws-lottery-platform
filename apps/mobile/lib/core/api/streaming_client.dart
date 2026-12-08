import 'package:http/http.dart' as http;

import 'streaming_client_io.dart' if (dart.library.js_interop) 'streaming_client_web.dart' as impl;

/// An HTTP client whose responses arrive as they are written, for the payment event stream. On the web the default
/// client buffers the whole body and the browser's EventSource cannot send the bearer token, so the web uses the
/// Fetch API (CORS mode, so the Authorization header goes and the body can be read); elsewhere dart:io streams anyway.
http.Client newStreamingClient() => impl.newStreamingClient();
