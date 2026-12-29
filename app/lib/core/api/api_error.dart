// One place that turns any failure into two things:
//
//  * a short, plain sentence that is safe to show the person using the app
//    (never an exception class, Dio text, a URL, JSON or a stack trace), and
//  * one developer log line with what failed, the endpoint path (no query
//    string), the HTTP status, the server's error code and its request id.
//
// The server answers every error with
//   {"error": "<plain sentence>", "code": "<snake_case>", "requestId": "<id>"}
// and puts the same id on the X-Request-Id header, so the id in a log line
// or a Crashlytics report leads straight to the server's log for that call.
//
// Nothing here logs tokens, headers, request or response bodies, emails or
// phone numbers. Screens call [userMessage]; repositories and background
// work call [logFailure].

import 'dart:async' show TimeoutException;
import 'dart:convert' show jsonDecode;
import 'dart:io' show HttpException, SocketException, TlsException;

import 'package:dio/dio.dart';
import 'package:flutter/foundation.dart' show debugPrint;
import 'package:flutter/services.dart' show PlatformException;

import '../brand.g.dart';
import '../utils/analytics_service.dart';

/// The sentences people see. Server 4xx text is shown as written (it is
/// written for users); these cover everything else.
abstract final class ErrorMessages {
  static const offline = "Can't reach $kBrandName. Check your connection and try again.";
  static const timeout = 'This is taking too long. Please try again.';
  static const insecure = "Couldn't make a secure connection to $kBrandName. Check your connection and try again.";
  static const server = 'Something went wrong on our side. Please try again in a moment.';
  static const sessionEnded = 'Your session has ended. Please sign in again.';
  static const signInFailed = "That didn't work. Please check your details and try again.";
  static const forbidden = "You don't have access to that.";
  static const notFound = "We couldn't find that. It may have been removed.";
  static const conflict = 'That was changed somewhere else. Please refresh and try again.';
  static const tooLarge = 'That file is too large.';
  static const rateLimited = 'Too many tries. Please wait a moment and try again.';
  static const badRequest = "Something in that request wasn't right. Please check it and try again.";
  static const cancelled = 'That was cancelled.';
  static const generic = 'Something went wrong. Please try again.';
}

/// What kind of failure it was; decides the message and whether it is
/// worth a Crashlytics report.
enum FailureKind { offline, timeout, insecure, unauthorized, client, server, cancelled, unexpected }

/// The server's error details on a failed request, read from the body and
/// the X-Request-Id header. Usable straight off any [DioException].
extension ApiErrorDetails on DioException {
  Map<String, dynamic>? get _errorBody {
    final data = response?.data;
    if (data is Map) return data.cast<String, dynamic>();
    // A JSON body sent without a JSON content type arrives as a string.
    if (data is String && data.trimLeft().startsWith('{')) {
      try {
        final decoded = jsonDecode(data);
        if (decoded is Map) return decoded.cast<String, dynamic>();
      } catch (_) {
        // Not JSON after all; there is no error body to read.
      }
    }
    return null;
  }

  /// The server's request id for this call, for logs and support.
  String? get requestId {
    final header = response?.headers.value('x-request-id');
    if (header != null && header.isNotEmpty) return header;
    final id = _errorBody?['requestId'];
    return id is String && id.isNotEmpty ? id : null;
  }

  /// The server's machine-readable error code (e.g. "email_not_verified").
  String? get errorCode {
    final code = _errorBody?['code'];
    return code is String && code.isNotEmpty ? code : null;
  }

  /// The server's "error" text, only when it reads as a sentence meant for
  /// people (older servers sent fragments like "invalid token").
  String? get serverMessage => _usableSentence(_errorBody?['error']);
}

String? _usableSentence(Object? value) {
  if (value is! String) return null;
  final s = value.trim();
  if (s.isEmpty || s.length > 300 || s.contains('\n') || s.contains('://')) return null;
  if (s.contains('Exception') || s.contains('{') || s.contains('<')) return null;
  // Sentences start with a capital and have more than one word; old
  // fragments ("invalid token", "forbidden") don't.
  final first = s.codeUnitAt(0);
  final startsUpper = first >= 0x41 && first <= 0x5A; // A-Z
  return startsUpper && s.contains(' ') ? s : null;
}

/// A failure, read once, with a user message and a safe developer summary.
class Failure {
  Failure._({
    required this.kind,
    required this.message,
    required this.cause,
    this.status,
    this.code,
    this.requestId,
    this.method,
    this.path,
    this.isBug = false,
  });

  final FailureKind kind;

  /// Safe to show to the person using the app.
  final String message;

  /// Short developer-safe cause, e.g. "DioException.receiveTimeout" or
  /// "FormatException: Unexpected character".
  final String cause;
  final int? status;
  final String? code;
  final String? requestId;
  final String? method;

  /// The endpoint path, without host or query string.
  final String? path;

  /// The app's own code failed (a Dart [Error] such as a bad cast, or
  /// data it couldn't parse), rather than the network, the server or a
  /// plugin saying no. Only these are sent to Crashlytics by [logFailure].
  final bool isBug;

  bool get isNetwork => kind == FailureKind.offline || kind == FailureKind.timeout || kind == FailureKind.insecure;

  factory Failure.from(Object error) {
    if (error is Failure) return error;
    if (error is DioException) return _fromDio(error);
    return _fromOther(error);
  }

  static Failure _fromDio(DioException e) {
    final opts = e.requestOptions;
    final status = e.response?.statusCode;
    final path = _pathOf(opts);
    final authPath = path.startsWith('/auth/');
    Failure make(FailureKind kind, String message, String cause) => Failure._(
          kind: kind,
          message: message,
          cause: cause,
          status: status,
          code: e.errorCode,
          requestId: e.requestId,
          method: opts.method,
          path: path,
        );

    switch (e.type) {
      case DioExceptionType.connectionTimeout:
      case DioExceptionType.sendTimeout:
      case DioExceptionType.receiveTimeout:
      case DioExceptionType.transformTimeout:
        return make(FailureKind.timeout, ErrorMessages.timeout, 'DioException.${e.type.name}');
      case DioExceptionType.badCertificate:
        return make(FailureKind.insecure, ErrorMessages.insecure, 'DioException.badCertificate');
      case DioExceptionType.cancel:
        return make(FailureKind.cancelled, ErrorMessages.cancelled, 'DioException.cancel');
      case DioExceptionType.connectionError:
        {
          final inner = e.error;
          if (inner is TlsException) {
            return make(FailureKind.insecure, ErrorMessages.insecure, 'DioException.connectionError (${inner.runtimeType})');
          }
          return make(FailureKind.offline, ErrorMessages.offline,
              'DioException.connectionError${inner == null ? '' : ' (${inner.runtimeType})'}');
        }
      case DioExceptionType.unknown:
        {
          final inner = e.error;
          if (inner != null) {
            final f = _fromOther(inner);
            return Failure._(
              kind: f.kind,
              message: f.message,
              cause: 'DioException.unknown (${f.cause})',
              status: status,
              code: e.errorCode,
              requestId: e.requestId,
              method: opts.method,
              path: path,
              isBug: f.isBug,
            );
          }
          return make(FailureKind.unexpected, ErrorMessages.generic, 'DioException.unknown');
        }
      case DioExceptionType.badResponse:
        {
          final s = status ?? 0;
          final cause = 'HTTP $s';
          final text = e.serverMessage;
          if (s == 401) {
            // Off the sign-in paths a 401 means the session is over (the
            // client has already tried a refresh and signed out).
            if (!authPath) return make(FailureKind.unauthorized, text ?? ErrorMessages.sessionEnded, cause);
            return make(FailureKind.client, text ?? ErrorMessages.signInFailed, cause);
          }
          if (s >= 500) return make(FailureKind.server, text ?? ErrorMessages.server, cause);
          if (s >= 400) return make(FailureKind.client, text ?? _messageForStatus(s), cause);
          return make(FailureKind.unexpected, ErrorMessages.generic, cause);
        }
    }
  }

  static Failure _fromOther(Object error) {
    Failure make(FailureKind kind, String message, String cause) =>
        Failure._(kind: kind, message: message, cause: cause, isBug: error is Error || error is FormatException);
    if (error is TimeoutException) return make(FailureKind.timeout, ErrorMessages.timeout, 'TimeoutException');
    if (error is TlsException) {
      return make(FailureKind.insecure, ErrorMessages.insecure, error.runtimeType.toString());
    }
    if (error is SocketException) return make(FailureKind.offline, ErrorMessages.offline, 'SocketException');
    if (error is HttpException) return make(FailureKind.offline, ErrorMessages.offline, 'HttpException');
    if (error is FormatException) {
      // Leave out error.source: it can be a whole response body.
      return make(FailureKind.unexpected, ErrorMessages.generic, 'FormatException: ${_clip(error.message)}');
    }
    if (error is PlatformException) {
      return make(FailureKind.unexpected, ErrorMessages.generic, 'PlatformException(${error.code})');
    }
    return make(FailureKind.unexpected, ErrorMessages.generic, '${error.runtimeType}: ${_clip(error.toString())}');
  }

  /// One line for logs: what, where, status, code and request id. Holds no
  /// headers, bodies, query strings or personal data.
  String describe() {
    final parts = <String>[
      if (method != null && path != null) '$method $path',
      cause,
      if (code != null) 'code=$code',
      if (requestId != null) 'requestId=$requestId',
    ];
    return parts.join(' ');
  }

  @override
  String toString() => 'Failure(${describe()})';
}

String _pathOf(RequestOptions opts) {
  try {
    return opts.uri.path;
  } catch (_) {
    final p = opts.path;
    final q = p.indexOf('?');
    return q < 0 ? p : p.substring(0, q);
  }
}

String _messageForStatus(int status) => switch (status) {
      403 => ErrorMessages.forbidden,
      404 || 410 => ErrorMessages.notFound,
      409 => ErrorMessages.conflict,
      413 => ErrorMessages.tooLarge,
      429 => ErrorMessages.rateLimited,
      _ => ErrorMessages.badRequest,
    };

final _email = RegExp(r'[\w.+-]+@[\w-]+(\.[\w-]+)+');
final _bearer = RegExp(r'Bearer\s+\S+', caseSensitive: false);
final _longNumber = RegExp(r'\+?\d[\d -]{6,}\d');
final _queryString = RegExp(r'(/[^\s?]*)\?\S+');

/// One line, at most 160 characters, with emails, tokens, long numbers
/// (phones, cards) and query strings masked: a safety net for exception
/// text this file doesn't know the shape of.
String _clip(String s) {
  final safe = s
      .replaceAll(RegExp(r'\s+'), ' ')
      .replaceAll(_bearer, 'Bearer <token>')
      .replaceAll(_email, '<email>')
      .replaceAll(_longNumber, '<number>')
      .replaceAllMapped(_queryString, (m) => '${m[1]}?<query>')
      .trim();
  return safe.length <= 160 ? safe : '${safe.substring(0, 160)}…';
}

/// The sentence to show for [error] in a snackbar, banner or error state.
String userMessage(Object error) => Failure.from(error).message;

/// A developer-safe one-line summary of [error], for log lines.
String describeError(Object error) => Failure.from(error).describe();

/// Logs that [what] failed, e.g. `logFailure('bookings: load', e, stack: st)`.
///
/// Prints one line in debug builds (release builds mute debugPrint) and,
/// when the app's own code failed (a bad cast, unexpected JSON; see
/// [Failure.isBug]), records a non-fatal Crashlytics report with the same
/// safe summary. Server 5xx are already reported once by ApiClient with their
/// request id, so they aren't reported again here. Pass `report: false`
/// inside loops or for failures that are expected and harmless.
void logFailure(String what, Object error, {StackTrace? stack, bool report = true}) {
  final failure = Failure.from(error);
  debugPrint('$what failed: ${failure.describe()}');
  if (report && failure.isBug) {
    final st = stack ?? (error is DioException ? error.stackTrace : null);
    AnalyticsService.instance.logCrash(failure, st, context: what);
  }
}
