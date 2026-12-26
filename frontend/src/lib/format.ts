const dateTime = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' });
export const formatDate = (iso: string) => dateTime.format(new Date(iso));
export const formatNumber = (n: number) => n.toLocaleString();
export const formatUSD = (n: number) => `$${n.toFixed(n !== 0 && n < 1 ? 4 : 2)}`;
export const plural = (n: number, word: string) => `${formatNumber(n)} ${word}${n === 1 ? '' : 's'}`;
export const languages = [['en', 'English'], ['hi', 'Hindi']] as const;
