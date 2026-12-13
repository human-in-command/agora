/*
 * Agora v2 — api-prices.js: the API price table, the reference of the "API price equivalent"
 * of the Consumption screen.
 *
 * TO BE UPDATED BY HAND: change the date and the lines, nothing else.
 * Public prices, in dollars per million tokens:
 *   input / output / cache write / cache read.
 * Cache write at the 1 h rate (2 × input): Claude Code writes its cache for one hour (logs:
 * 99% of writes).
 * The key is the model identifier without its effort suffix (`claude-haiku-5-5-medium` reads
 * `claude-haiku-5-5`). A model absent from here (an unknown identifier) shows as
 * "unpriced": never counted as zero without saying so.
 */

export const DATE_PRICES = '13/12/2026';

export const API_PRICES = {
  //                     input   output  cache write  cache read
  'claude-fable-5-2':  [8,     40,     16,          0.20],
  'claude-fable-5-1':  [10,    50,     20,          1],
  'claude-opus-5-5':   [4,     20,     8,           0.20],
  'claude-sonnet-5-5': [2,     10,     4,           0.10],
  'claude-haiku-5-5':  [0.10,  0.50,   0.20,        0.01],
  'claude-opus-4-8':   [5,     25,     10,          0.50],
  'claude-opus-4-6':   [5,     25,     10,          0.50],
  'claude-sonnet-5':   [2,     10,     4,           0.20],
  // same models under another name (Cursor)
  'claude-opus-5.5':   [4,     20,     8,           0.20],
  'claude-sonnet-5-thinking': [2, 10,   4,           0.20],
  // Google Gemini (ai.google.dev/gemini-api/docs/pricing, standard paid tier as of
  // 21/11/2026; output = answer + thinking; implicit cache counted at the input price;
  // Carbon and Argon move to 4 / 20 / 4 / 0,20 on 01/12/2026, Flash 3.6–3.8 to 1,50 / 7,50 /
  // 1,50 / 0,15 on 01/01/2027;
  // Antigravity Orchestrators mix two models without a per-model breakdown: left "unpriced")
  'gemini-4-carbon':        [2,     10,    2,     0.10],
  'gemini-4-argon':         [2,     10,    2,     0.10],
  'gemini-4-neon':          [3,     15,    3,     0.15],
  'gemini-4-hydrogen':      [1.50,  7.50,  1.50,  0.075],
  'gemini-3.8-flash':       [0.75,  3.75,  0.75,  0.075],
  'gemini-3.7-flash':       [0.75,  3.75,  0.75,  0.075],
  'gemini-3.6-flash':       [0.75,  3.75,  0.75,  0.075],
  'gemini-3.5-flash':       [0.75,  3.75,  0.75,  0.075],
  'gemini-3.5-flash-lite':  [0.30,  2.50,  0.30,  0.03],
  'gemini-3.1-pro':         [2,     12,    2,     0.20],
  'gemini-3.1-pro-preview': [2,     12,    2,     0.20],
  'gemini-3.1-flash-lite':  [0.25,  1.50,  0.25,  0.025],
  'gemini-3-flash':         [0.50,  3,     0.50,  0.05],
  'gemini-3-flash-preview': [0.50,  3,     0.50,  0.05],
  'gemini-2.5-pro':         [1.25,  10,    1.25,  0.125],
  'gemini-2.5-flash':       [0.30,  2.50,  0.30,  0.03],
  'gemini-2.5-flash-lite':  [0.10,  0.40,  0.10,  0.01],
  // GLM (Z.ai): cache write counted as input, cache read at 20% of input
  'glm-5.4':           [1.40,  4.40,   1.40,        0.28],
  'glm-5.3':           [1.30,  4.60,   1.30,        0.26],
  'glm-5.3-flash':     [0.15,  0.50,   0.15,        0.03],
};
