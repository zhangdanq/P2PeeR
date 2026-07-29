import 'package:flutter/material.dart';

abstract final class P2PeerColors {
  static const ink = Color(0xFF18332C);
  static const forest = Color(0xFF0A2A22);
  static const forestSoft = Color(0xFF123B31);
  static const mint = Color(0xFFB9F54A);
  static const mintPale = Color(0xFFEFFFD2);
  static const paper = Color(0xFFFBFCF7);
  static const canvas = Color(0xFFEEF0E9);
  static const line = Color(0xFFDDE2D8);
  static const quiet = Color(0xFF71837B);
  static const orange = Color(0xFFFF8F5A);
}

ThemeData buildP2PeerTheme() {
  final scheme = ColorScheme.fromSeed(
    seedColor: P2PeerColors.mint,
    brightness: Brightness.light,
    primary: P2PeerColors.forest,
    surface: P2PeerColors.paper,
  );
  return ThemeData(
    useMaterial3: true,
    colorScheme: scheme,
    scaffoldBackgroundColor: P2PeerColors.canvas,
    fontFamily: 'Avenir Next',
    textTheme: const TextTheme(
      headlineLarge: TextStyle(
        fontSize: 42,
        fontWeight: FontWeight.w700,
        letterSpacing: -2.2,
      ),
      headlineMedium: TextStyle(
        fontSize: 29,
        fontWeight: FontWeight.w700,
        letterSpacing: -1.2,
      ),
      titleLarge: TextStyle(
        fontSize: 20,
        fontWeight: FontWeight.w700,
        letterSpacing: -0.5,
      ),
      titleMedium: TextStyle(fontSize: 15, fontWeight: FontWeight.w700),
      bodyMedium: TextStyle(fontSize: 13, height: 1.5),
    ).apply(bodyColor: P2PeerColors.ink, displayColor: P2PeerColors.ink),
    inputDecorationTheme: InputDecorationTheme(
      filled: true,
      fillColor: Colors.white,
      contentPadding: const EdgeInsets.symmetric(horizontal: 16, vertical: 15),
      border: OutlineInputBorder(
        borderRadius: BorderRadius.circular(14),
        borderSide: BorderSide.none,
      ),
      enabledBorder: OutlineInputBorder(
        borderRadius: BorderRadius.circular(14),
        borderSide: const BorderSide(color: P2PeerColors.line),
      ),
      focusedBorder: OutlineInputBorder(
        borderRadius: BorderRadius.circular(14),
        borderSide: const BorderSide(color: Color(0xFF7CA935), width: 1.5),
      ),
    ),
    filledButtonTheme: FilledButtonThemeData(
      style: FilledButton.styleFrom(
        foregroundColor: P2PeerColors.ink,
        backgroundColor: P2PeerColors.mint,
        padding: const EdgeInsets.symmetric(horizontal: 18, vertical: 15),
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(14)),
        textStyle: const TextStyle(fontWeight: FontWeight.w700),
      ),
    ),
    cardTheme: CardThemeData(
      elevation: 0,
      color: P2PeerColors.paper,
      margin: EdgeInsets.zero,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(22),
        side: const BorderSide(color: P2PeerColors.line),
      ),
    ),
  );
}
