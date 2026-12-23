const texts = {
  en: {
    whyLocation: 'See the stops around you, with their lines and distance.', display: 'Display', byTime: 'By time', byLine: 'By line',
    recent: 'Recent stops', results: 'Stops', min: 'min', walk: '{n} min walk', atStop: 'At {s}', away1: '1 stop away', awayN: '{n} stops away',
    waiting: 'Not started yet, leaves from {s}', here: 'Arriving', towards: 'Next stop: {s}', arrived: 'Trip finished', then: 'then',
    colours: 'Line colors:', late: '{n} min late', early: '{n} min early',
    tagline: 'Next departures, with the delays that matter.', signIn: 'Sign in',
    favorites: 'Favorites', nearby: 'Nearby', edit: 'Edit', done: 'Done', refresh: 'Refresh',
    noFavorites: 'Open a stop and tap the star to keep it here.',
    useLocation: 'Show stops around me', locating: 'Finding your position…',
    locationDenied: 'Location is off for this app. Allow it in Settings › Privacy › Location Services.',
    locationFailed: 'Your position could not be found. Try again.', noNearby: 'No stop within 5 km.',
    search: 'Search for a stop', noResults: 'No stop matches “{q}”.', settings: 'Settings', back: 'Back',
    chooseTime: 'Choose date and time', slideTime: 'Slide to change the time', lines: 'Lines', direction: 'Direction',
    now: 'Now', today: 'Today', yesterday: 'Yesterday', tomorrow: 'Tomorrow', all: 'All', everyDirection: 'All directions',
    earlier: 'Earlier departures', later: 'Later departures', noDepartures: 'No departures found.', loading: 'Loading…',
    platform: 'Pl. {p}', stopPoint: 'Stop {p}', canceled: 'Cancelled', skipped: 'Does not stop', added: 'Extra',
    noLive: 'no live data', onTime: 'on time', left: 'left', every: 'every {n} min', message: 'Message',
    save: 'Save {x}', unsave: 'Remove {x} from favorites', remove: 'Remove', up: 'Move up', down: 'Move down',
    alerts1: '1 disruption', alertsN: '{n} disruptions', more: 'Until {t}',
    offline: 'No connection. Showing data from {t}.', stale: 'Live delays are interrupted since {t}.',
    noRealtime: 'Live delays are not set up: scheduled times only.', failed: 'Could not load. Retrying…',
    preparing: 'The timetable is being prepared. This takes a minute or two.',
    language: 'Language', automatic: 'Automatic', signOut: 'Sign out', source: 'Data:', version: 'Timetable of {v}',
    signedAs: 'Signed in as {n}', install: 'To install: tap Share, then “Add to Home Screen”.',
    tripGone: 'This trip is no longer in the timetable.', gone: 'This stop is no longer in the timetable.',
    login_expired: 'The sign-in took too long. Try again.', login_denied: 'Access was refused by the sign-in service.',
    login_unavailable: 'The sign-in service cannot be reached.', login_failed: 'Sign-in failed. Try again.',
    m_train: 'Train', m_metro: 'Metro', m_tram: 'Tram', m_bus: 'Bus', m_boat: 'Boat', m_cable: 'Cable car',
  },
  fr: {
    whyLocation: 'Voyez les arrêts autour de vous, avec leurs lignes et la distance.', display: 'Affichage', byTime: 'Par heure', byLine: 'Par ligne',
    recent: 'Arrêts récents', results: 'Arrêts', min: 'min', walk: '{n} min à pied', atStop: 'À {s}', away1: 'à 1 arrêt', awayN: 'à {n} arrêts',
    waiting: 'Pas encore parti, départ de {s}', here: 'À l’approche', towards: 'Prochain arrêt : {s}', arrived: 'Course terminée', then: 'puis',
    colours: 'Couleurs des lignes :', late: '{n} min de retard', early: '{n} min d’avance',
    tagline: 'Les prochains départs, avec les vrais retards.', signIn: 'Se connecter',
    favorites: 'Favoris', nearby: 'À proximité', edit: 'Modifier', done: 'Terminé', refresh: 'Actualiser',
    noFavorites: 'Ouvrez un arrêt et touchez l’étoile pour le retrouver ici.',
    useLocation: 'Afficher les arrêts autour de moi', locating: 'Recherche de votre position…',
    locationDenied: 'La localisation est désactivée pour cette app. Autorisez-la dans Réglages › Confidentialité › Service de localisation.',
    locationFailed: 'Position introuvable. Réessayez.', noNearby: 'Aucun arrêt à moins de 5 km.',
    search: 'Rechercher un arrêt', noResults: 'Aucun arrêt ne correspond à « {q} ».', settings: 'Réglages', back: 'Retour',
    chooseTime: 'Choisir la date et l’heure', slideTime: 'Glisser pour changer l’heure', lines: 'Lignes', direction: 'Direction',
    now: 'Maintenant', today: 'Aujourd’hui', yesterday: 'Hier', tomorrow: 'Demain', all: 'Tout', everyDirection: 'Toutes directions',
    earlier: 'Départs précédents', later: 'Départs suivants', noDepartures: 'Aucun départ trouvé.', loading: 'Chargement…',
    platform: 'Voie {p}', stopPoint: 'Quai {p}', canceled: 'Supprimé', skipped: 'Arrêt non desservi', added: 'Suppl.',
    noLive: 'sans temps réel', onTime: 'à l’heure', left: 'parti', every: 'toutes les {n} min', message: 'Message',
    save: 'Enregistrer {x}', unsave: 'Retirer {x} des favoris', remove: 'Retirer', up: 'Monter', down: 'Descendre',
    alerts1: '1 perturbation', alertsN: '{n} perturbations', more: 'Jusqu’au {t}',
    offline: 'Pas de connexion. Données de {t}.', stale: 'Retards en direct interrompus depuis {t}.',
    noRealtime: 'Temps réel non configuré : horaires théoriques uniquement.', failed: 'Chargement impossible. Nouvel essai…',
    preparing: 'L’horaire est en préparation. Cela prend une à deux minutes.',
    language: 'Langue', automatic: 'Automatique', signOut: 'Se déconnecter', source: 'Données :', version: 'Horaire du {v}',
    signedAs: 'Connecté en tant que {n}', install: 'Pour installer : touchez Partager, puis « Sur l’écran d’accueil ».',
    tripGone: 'Cette course n’est plus dans l’horaire.', gone: 'Cet arrêt n’est plus dans l’horaire.',
    login_expired: 'La connexion a pris trop de temps. Réessayez.', login_denied: 'Accès refusé par le service de connexion.',
    login_unavailable: 'Le service de connexion est injoignable.', login_failed: 'Échec de la connexion. Réessayez.',
    m_train: 'Train', m_metro: 'Métro', m_tram: 'Tram', m_bus: 'Bus', m_boat: 'Bateau', m_cable: 'Remontée',
  },
};

export let lang = 'en';
export function setLang(choice) {
  lang = choice || (navigator.languages.map(l => l.slice(0, 2)).find(l => texts[l]) ?? 'en');
  document.documentElement.lang = lang;
  for (const e of document.querySelectorAll('[data-t]')) e.textContent = t(e.dataset.t);
  for (const e of document.querySelectorAll('[data-label]')) e.setAttribute('aria-label', t(e.dataset.label));
}
export const t = (key, vars = {}) => (texts[lang][key] ?? key).replace(/\{(\w+)\}/g, (_, k) => vars[k]);

const fmt = o => {
  const cache = {};
  return s => (cache[lang] ??= new Intl.DateTimeFormat(lang === 'fr' ? 'fr-CH' : 'en-GB', { timeZone: 'Europe/Zurich', ...o })).format(s * 1000);
};
export const clock = fmt({ hour: '2-digit', minute: '2-digit' });
export const longDay = fmt({ weekday: 'long', day: 'numeric', month: 'long' });
export const weekday = fmt({ weekday: 'short', day: 'numeric', month: 'short' });
const iso = new Intl.DateTimeFormat('sv-SE', { timeZone: 'Europe/Zurich', year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' });
/** Swiss wall-clock time as "YYYY-MM-DDTHH:MM", whatever the phone's time zone. */
export const toLocal = s => iso.format(s * 1000).replace(' ', 'T');
export function fromLocal(v) {
  const wanted = Date.parse(v + ':00Z') / 1000;
  let s = wanted - 3600;
  for (let i = 0; i < 2; i++) s += wanted - Date.parse(toLocal(s) + ':00Z') / 1000;
  return s;
}
export function dayName(s, now) {
  const d = x => Date.parse(toLocal(x).slice(0, 10)) / 86400000;
  const n = d(s) - d(now);
  return n === 0 ? t('today') : n === -1 ? t('yesterday') : n === 1 ? t('tomorrow') : weekday(s);
}
