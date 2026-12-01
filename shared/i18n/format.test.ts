import { describe, expect, test } from "bun:test";
import { formatDuration } from "./format";

describe("formatDuration", () => {
	test("English keeps the two coarsest units", () => {
		expect(formatDuration(3 * 86400 + 4 * 3600 + 59, "en")).toBe("3d 4h");
		expect(formatDuration(2 * 3600, "en")).toBe("2h 0m");
		expect(formatDuration(5 * 60 + 7, "en")).toBe("5m");
		expect(formatDuration(45, "en")).toBe("45s");
	});

	test("never negative or fractional", () => {
		expect(formatDuration(-5, "en")).toBe("0s");
		expect(formatDuration(59.9, "en")).toBe("59s");
	});

	test("units follow the locale", () => {
		expect(formatDuration(3 * 86400 + 4 * 3600, "ja")).toBe("3日4時間");
		expect(formatDuration(5 * 60, "ko")).toBe("5분");
	});
});
