// The one place that turns failures into what people see and what
// developers log (core/api/api_error.dart).

import 'dart:async';
import 'dart:io';

import 'package:dio/dio.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/core/api/api_error.dart';

RequestOptions _opts(String path) => RequestOptions(path: path, method: 'GET', baseUrl: 'https://api.example.test');

DioException _http(int status, Object? body, {String path = '/places/p1?lat=6.9&lng=79.8', Map<String, List<String>> headers = const {}}) {
  final opts = _opts(path);
  return DioException.badResponse(
    statusCode: status,
    requestOptions: opts,
    response: Response(requestOptions: opts, statusCode: status, data: body, headers: Headers.fromMap(headers)),
  );
}

void main() {
  test("a 4xx shows the server's sentence and keeps its code and request id", () {
    final e = _http(
      409,
      {'error': 'That time is already booked.', 'code': 'slot_taken', 'requestId': 'body-id'},
      headers: {'x-request-id': ['hdr-id']},
    );
    final f = Failure.from(e);
    expect(f.message, 'That time is already booked.');
    expect(f.kind, FailureKind.client);
    expect(f.code, 'slot_taken');
    expect(f.requestId, 'hdr-id'); // the header wins over the body
    expect(e.requestId, 'hdr-id');
    expect(e.errorCode, 'slot_taken');
  });

  test('the request id falls back to the body when there is no header', () {
    expect(_http(400, {'error': 'Please enter a valid email address.', 'requestId': 'r-1'}).requestId, 'r-1');
  });

  test('an old-style fragment is replaced by a plain sentence for its status', () {
    expect(userMessage(_http(404, {'error': 'invalid id'})), ErrorMessages.notFound);
    expect(userMessage(_http(403, {'error': 'forbidden'})), ErrorMessages.forbidden);
    expect(userMessage(_http(429, null)), ErrorMessages.rateLimited);
    expect(userMessage(_http(400, 'Bad Request')), ErrorMessages.badRequest);
  });

  test('a JSON body sent as text is still read', () {
    expect(userMessage(_http(422, '{"error":"Please choose a date.","code":"validation_failed"}')), 'Please choose a date.');
  });

  test('a 5xx without a usable body says it was our side', () {
    final f = Failure.from(_http(502, '<html>Bad gateway</html>'));
    expect(f.message, ErrorMessages.server);
    expect(f.kind, FailureKind.server);
  });

  test('a 401 off the sign-in paths means the session ended', () {
    expect(userMessage(_http(401, {'error': 'invalid token'}, path: '/me')), ErrorMessages.sessionEnded);
    expect(Failure.from(_http(401, null, path: '/me')).kind, FailureKind.unauthorized);
  });

  test('a 401 on sign-in keeps the server sentence', () {
    expect(
      userMessage(_http(401, {'error': 'Email or password is incorrect.'}, path: '/auth/login')),
      'Email or password is incorrect.',
    );
    expect(userMessage(_http(401, null, path: '/auth/login')), ErrorMessages.signInFailed);
  });

  test('network failures get plain sentences', () {
    expect(
      userMessage(DioException.connectionError(requestOptions: _opts('/places'), reason: 'Failed host lookup')),
      ErrorMessages.offline,
    );
    expect(
      userMessage(DioException.receiveTimeout(timeout: const Duration(seconds: 10), requestOptions: _opts('/places'))),
      ErrorMessages.timeout,
    );
    expect(
      userMessage(DioException(requestOptions: _opts('/places'), type: DioExceptionType.badCertificate)),
      ErrorMessages.insecure,
    );
    expect(
      userMessage(DioException.connectionError(
        requestOptions: _opts('/places'),
        reason: 'handshake',
        error: const HandshakeException('CERTIFICATE_VERIFY_FAILED'),
      )),
      ErrorMessages.insecure,
    );
    expect(userMessage(const SocketException('Connection refused')), ErrorMessages.offline);
    expect(userMessage(TimeoutException('slow')), ErrorMessages.timeout);
  });

  test('app-side failures never show their text and count as bugs', () {
    final parse = Failure.from(const FormatException('Unexpected character', '{"secret":"body"}'));
    expect(parse.message, ErrorMessages.generic);
    expect(parse.isBug, isTrue);
    expect(parse.describe(), isNot(contains('secret')));

    final plugin = Failure.from(PlatformException(code: 'denied', message: 'User said no'));
    expect(plugin.message, ErrorMessages.generic);
    expect(plugin.isBug, isFalse);

    expect(Failure.from(StateError('oops')).isBug, isTrue);
    expect(Failure.from(_http(500, null)).isBug, isFalse);
  });

  test('the log line has method, path without query, status, code and request id only', () {
    final line = describeError(_http(
      400,
      {'error': 'Please enter a valid email address.', 'code': 'bad_request'},
      path: '/auth/forgot-password?email=someone%40example.test',
      headers: {'x-request-id': ['abc-123']},
    ));
    expect(line, 'GET /auth/forgot-password HTTP 400 code=bad_request requestId=abc-123');
    expect(line, isNot(contains('example.test')));
    expect(line, isNot(contains('valid email'))); // the body stays out of logs
  });

  test('unknown errors are clipped and masked in log lines', () {
    final line = describeError(Exception('failed for someone@example.test at /x?token=abc, Bearer abc.def'));
    expect(line, isNot(contains('someone@example.test')));
    expect(line, isNot(contains('token=abc')));
    expect(line, isNot(contains('abc.def')));
  });

  test('ErrorMessages and Failure pass through Failure.from unchanged', () {
    final f = Failure.from(_http(404, null));
    expect(identical(Failure.from(f), f), isTrue);
  });
}
