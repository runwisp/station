// Units the runtime settings' number fields offer.
export const KiB = 1024;
export const HOUR = 3_600_000;

export const byteUnits = [
    { value: 1, label: "B" },
    { value: KiB, label: "KB" },
    { value: KiB ** 2, label: "MB" },
    { value: KiB ** 3, label: "GB" },
];

export const durationUnits = [
    { value: 1000, label: "Seconds" },
    { value: 60_000, label: "Minutes" },
    { value: HOUR, label: "Hours" },
];

export const ageUnits = [
    { value: 60_000, label: "Minutes" },
    { value: HOUR, label: "Hours" },
    { value: 24 * HOUR, label: "Days" },
];
