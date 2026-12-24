import type { Project } from '../daemon/types.ts';

const project = (id: string, name: string, path: string): Project => ({ id, name, path });

/** Where browsers are open now, and where some were before. */
export const PROJECTS: Project[] = [
  project('p_webshop', 'webshop', 'C:\\code\\webshop'),
  project('p_control', 'control-room', 'C:\\code\\control-room'),
  project('p_handbook', 'handbook', '/home/dev/code/handbook'),
  project('p_timetable', 'timetable-app', 'C:\\code\\timetable-app'),
];

export const FORMER: Project[] = [
  project('p_mailer', 'mailer', '/home/dev/code/mailer'),
  project('p_invoices', 'invoices', 'C:\\code\\invoices'),
  project('p_playground', 'playground', 'C:\\code\\playground'),
];
