package main

import "log"

// shouldLog は現在のログレベルでログを出力すべきか判定
func shouldLog(level string) bool {
	levels := map[string]int{"INFO": 1, "WARN": 2, "ERROR": 3, "FATAL": 4}
	currentLevel := levels[logLevel]
	targetLevel := levels[level]
	return targetLevel >= currentLevel
}

// logInfo はINFOレベルのログを出力
func logInfo(format string, args ...interface{}) {
	if shouldLog("INFO") {
		log.Printf("[INFO] "+format, args...)
	}
}

// logWarn はWARNレベルのログを出力
func logWarn(format string, args ...interface{}) {
	if shouldLog("WARN") {
		log.Printf("[WARN] "+format, args...)
	}
}

// logError はERRORレベルのログを出力
func logError(format string, args ...interface{}) {
	if shouldLog("ERROR") {
		log.Printf("[ERROR] "+format, args...)
	}
}


