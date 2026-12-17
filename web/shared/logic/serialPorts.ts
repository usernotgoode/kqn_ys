export const defaultFormat = { baudrate: 9600, bytesize: 8, parity: "N", stopbits: 1 };
export type SerialPort = { id: string; name: string; path: string } & typeof defaultFormat;
export const baudRates = [1200, 2400, 4800, 9600, 19200, 38400, 57600, 115200];
