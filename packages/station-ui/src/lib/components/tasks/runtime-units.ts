// Units the log size cap offers.
export const KiB = 1024;

export const byteUnits = [
    { value: 1, label: "B" },
    { value: KiB, label: "KB" },
    { value: KiB ** 2, label: "MB" },
    { value: KiB ** 3, label: "GB" },
];
