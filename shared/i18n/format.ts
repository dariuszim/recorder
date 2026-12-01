// Locale-aware formatting through Intl, so numbers and units follow the
// display language without catalog strings of their own.

type DurationUnit = "days" | "hours" | "minutes" | "seconds";

// Intl.DurationFormat is newer than the TypeScript lib this repo targets.
type DurationFormatCtor = new (
	locale: string,
	options: Record<string, string>,
) => { format(d: Partial<Record<DurationUnit, number>>): string };

const durationFormat = (Intl as unknown as { DurationFormat?: DurationFormatCtor }).DurationFormat;

const singular: Record<DurationUnit, string> = {
	days: "day",
	hours: "hour",
	minutes: "minute",
	seconds: "second",
};

// formatDuration renders seconds as the two coarsest units that matter ("3d 4h",
// "4h 0m", "5m", "45s" in English), so a span of weeks doesn't print a minute
// count nobody reads. Units are narrow: "3日4時間" in Japanese.
export function formatDuration(totalSec: number, locale: string): string {
	const s = Math.max(0, Math.floor(totalSec));
	const d = Math.floor(s / 86400);
	const h = Math.floor(s / 3600) % 24;
	const m = Math.floor(s / 60) % 60;
	const parts: [DurationUnit, number][] =
		d > 0 ? [["days", d], ["hours", h]]
		: h > 0 ? [["hours", h], ["minutes", m]]
		: m > 0 ? [["minutes", m]]
		: [["seconds", s]];

	if (durationFormat) {
		// A zero second unit ("4h 0m") is shown, as DurationFormat would drop it.
		const options: Record<string, string> = { style: "narrow" };
		for (const [unit] of parts) options[`${unit}Display`] = "always";
		return new durationFormat(locale, options).format(Object.fromEntries(parts));
	}
	return parts
		.map(([unit, n]) =>
			new Intl.NumberFormat(locale, { style: "unit", unit: singular[unit], unitDisplay: "narrow" }).format(n),
		)
		.join(" ");
}
