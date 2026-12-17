// @ts-check
/*
 * Odea v2 — network-texts-pure.js: the texts of the scene: the series of the strip, the open/closed counter of the period and how many threads are drawn. It reads the strip histogram: layer 1.
 *
 * Pure logic: neither DOM nor network.
 */

import { tn } from './i18n-pure.js';
import { histogram } from './network-strip-pure.js';

/**
 * The strip series: the server total series (`window.series`, all threads of the period) if
 * it has the right length; else the sum of the series of served threads (older server).
 */
export function timelineSeries(w) {
  if (!w) return [];
  if (Array.isArray(w.series) && w.series.length === w.buckets) return w.series.slice();
  return histogram(w.threads, w.buckets);
}

/**
 * The counter of the period threads, "21 open · 39 closed" (the scene does not draw closed
 * ones). `total`: threads that spoke; `ouverts`: those still open; `dessines`: those of the
 * scene, said in addition when open ones are missing (long period, threads whose sessions
 * have all ended).
 */
export function openClosedText(total, openList, drawn) {
  const closedList = Math.max(0, total - openList);
  const chunkList = [tn('net.open', openList)];
  if (closedList) chunkList.push(tn('net.closed', closedList));
  if (drawn < openList) chunkList.push(tn('net.drawn', drawn));
  return chunkList.join(' · ');
}

/**
 * "52 drawn" when the scene shows fewer threads than the period has; '' otherwise.
 */
export function drawnText(total, drawn) {
  if (!(drawn < total)) return '';
  return tn('net.drawn', drawn);
}
