// Validate-before-submit for State classes. On submit, call
// `checkRequired({...})` with each field's error message (or null when it's
// fine). Nothing should be sent unless it returns true. Failing fields glow
// (wrap them in FieldGlow with `key: fieldKey(k)`, `error: hasFieldError(k)`,
// `message: fieldError(k)`); the first one scrolls into view and takes
// focus. From each field's onChanged, call `recheckField(k, message)` so its
// glow clears the moment it becomes valid.

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

mixin RequiredFields<T extends StatefulWidget> on State<T> {
  final Map<String, String> _fieldErrors = {};
  final Map<String, GlobalKey> _fieldKeys = {};
  final Map<String, FocusNode> _fieldFocus = {};

  GlobalKey fieldKey(String field) => _fieldKeys.putIfAbsent(field, GlobalKey.new);

  /// Lets checkRequired focus this field when it's the first one in error.
  void registerFieldFocus(String field, FocusNode node) => _fieldFocus[field] = node;

  bool hasFieldError(String field) => _fieldErrors.containsKey(field);
  String? fieldError(String field) => _fieldErrors[field];

  /// Rules are checked in order; the first failing one is scrolled to.
  bool checkRequired(Map<String, String?> rules) {
    final errors = <String, String>{
      for (final e in rules.entries)
        if (e.value != null) e.key: e.value!,
    };
    setState(() {
      _fieldErrors
        ..clear()
        ..addAll(errors);
    });
    if (errors.isEmpty) return true;
    HapticFeedback.lightImpact();
    final first = rules.keys.firstWhere(errors.containsKey);
    final ctx = _fieldKeys[first]?.currentContext;
    if (ctx != null) {
      final instant = MediaQuery.maybeDisableAnimationsOf(context) ?? false;
      Scrollable.ensureVisible(
        ctx,
        alignment: 0.2,
        duration: instant ? Duration.zero : const Duration(milliseconds: 250),
      );
    }
    _fieldFocus[first]?.requestFocus();
    return false;
  }

  /// Updates a field that's already flagged: clears it once [message] is
  /// null, or swaps the message (e.g. "Enter your email" → "Check the
  /// email address"). Fields that aren't flagged stay quiet while typing.
  void recheckField(String field, String? message) {
    if (!_fieldErrors.containsKey(field)) return;
    setState(() {
      if (message == null) {
        _fieldErrors.remove(field);
      } else {
        _fieldErrors[field] = message;
      }
    });
  }

  void clearFieldErrors() {
    if (_fieldErrors.isEmpty) return;
    setState(_fieldErrors.clear);
  }
}

/// Shared rules so the same field reads the same everywhere.
abstract final class Rules {
  static final _email = RegExp(r'^[^\s@]+@[^\s@]+\.[^\s@]+$');

  static String? required(String? v, String message) =>
      (v == null || v.trim().isEmpty) ? message : null;

  static String? email(String? v) {
    final s = v?.trim() ?? '';
    if (s.isEmpty) return 'Enter your email';
    if (!_email.hasMatch(s)) return 'Check the email address';
    return null;
  }

  static String? password(String? v, {int min = 10, String empty = 'Enter a password'}) {
    final s = v ?? '';
    if (s.isEmpty) return empty;
    if (s.length < min) return 'Use at least $min characters';
    return null;
  }

  static String? code6(String? v) {
    final s = (v ?? '').replaceAll(RegExp(r'\s'), '');
    if (s.isEmpty) return 'Enter the 6-digit code';
    if (s.length != 6 || int.tryParse(s) == null) return 'The code is 6 digits';
    return null;
  }

  static String? when(bool missing, String message) => missing ? message : null;
}
