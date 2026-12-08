import 'package:fetch_client/fetch_client.dart';
import 'package:http/http.dart' as http;

http.Client newStreamingClient() => FetchClient(mode: RequestMode.cors, cache: RequestCache.noStore);
