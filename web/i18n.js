const texts = {
  en: {
    follow: 'My trips', followTrip: 'Follow this trip', followThis: 'Follow', cancel: 'Cancel', saveFollow: 'Follow',
    boardAt: 'I get on at', alightAt: 'I get off at', remind: 'Remind me', repeat: 'Repeat', nowhere: 'Not set', never: 'No reminder', before: '{n} min before',
    once: 'Only this trip. Choose days to follow this departure every week.', weekly: 'This departure, every week on the chosen days.',
    followedLines: 'Line alerts', noTrips: 'Nothing followed yet. Open a departure or plan a journey, then tap “Follow”: you get a reminder, then delays, platform changes and cancellations.',
    noLines: 'To hear about disruptions, open a stop, choose a line and tap “Alerts”.',
    notifications: 'Notifications', turnOn: 'Turn on', turnOff: 'Turn off', pushOff: 'Off on this phone.', pushOn: 'On for this phone.', pushDenied: 'Blocked. Allow them in Settings › Notifications › Slide.',
    pushInstall: 'Add Slide to your home screen first: iPhone only allows notifications for installed apps.', pushNone: 'This browser does not support notifications.',
    quiet: 'No line alerts from 22:00 to 06:00', testPush: 'Send a test', testSent: 'Sent. It should appear within seconds.', testFailed: 'It could not be delivered. Turn notifications off and on again.',
    lineAlerts: 'Alerts', lineAlertsOn: 'Alerts on', allGood: 'No disruption', copyLink: 'Copy link', linkCopied: 'Link copied. Anyone can open it, until a week after the trip.', linkFailed: 'The link could not be made. Try again.', linkMax: 'You already have 100 links. They go away a week after each trip.', linkIs: 'Copy this link:', linkGone: 'This link has expired or does not exist.',
    everyDays: 'Every {d}', notRunning: 'No upcoming departure found.', ended: 'Finished', editFollow: 'Change stop or days',
    offNext: 'Get off at the next stop', lastStop: 'Next stop is the last one', stopsLeft: '{n} stops to go',
    after: 'Next', arrival: 'Arrival', departure: 'Departure', missed: 'Missed it? Take the next one.', chooseStop: 'Choose where I get off',
    welcome: 'Trains, metros, trams, buses and boats at every stop in Switzerland, with the time they will really leave.',
    whoFor: 'The full app needs an account. The demo is open to everyone.', rightNow: 'Right now at', sourceCode: 'Source code on GitHub',
    wLive: 'Live, to the minute', wLiveText: 'Delays, platform changes and cancellations, refreshed every 30 seconds. You also see how many stops away your bus is.',
    wLate: 'Late ones stay on the board', wLateText: 'A bus due ten minutes ago that has not come yet is still listed. You can also look at earlier departures or pick another time.',
    wFollow: 'Follow your trip', wFollowText: 'A reminder before departure, news if anything changes, then your arrival time and when to get off. One tap switches to the next one.',
    wLines: 'Hear about disruptions', wLinesText: 'Choose the lines you use and get a notification when something is wrong.',
    wYours: 'Your stops, close at hand', wYoursText: 'Save favorites, find the stops around you, and add Slide to your home screen like any other app.',
    tryDemo: 'Try the demo', demoNote: 'Demo: live departures from a few stops.', demoOnly: 'This stop is not in the demo. Sign in to see every stop in Switzerland.', demoStops: 'Stops',
    byTime: 'Sort by time', byLine: 'Group by line',
    recent: 'Recent stops', results: 'Stops', min: 'min', walk: '{n} min walk', away1: '1 stop away', awayN: '{n} stops away',
    standing: 'Now at {s}', waiting: 'Not started yet, leaves from {s}', towards: 'Next stop: {s}', arrived: 'Trip finished', then: 'then',
    colours: 'Line colors:', late: '{n} min late', early: '{n} min early',
    tagline: 'Next departures, with the delays that matter.', signIn: 'Sign in',
    favorites: 'Favorites', nearby: 'Nearby', edit: 'Edit', done: 'Done',
    noFavorites: 'No favorites yet. Open a stop and tap the star to keep it here.',
    useLocation: 'Show the stops around me', locating: 'Finding your position…',
    locationDenied: 'Location is off for this app. Allow it in Settings › Privacy › Location Services.',
    locationFailed: 'Your position could not be found. Try again.', noNearby: 'No stop within 5 km.',
    search: 'Search for a stop', noResults: 'No stop matches “{q}”.', settings: 'Settings', back: 'Back',
    chooseTime: 'Choose date and time', slideTime: 'Slide to change the time', lines: 'Lines', direction: 'Direction',
    now: 'Now', today: 'Today', yesterday: 'Yesterday', tomorrow: 'Tomorrow', all: 'All', everyDirection: 'All directions',
    earlier: 'Earlier departures', later: 'Later departures', noDepartures: 'No departures found.', loading: 'Loading…',
    platform: 'Pl. {p}', stopPoint: 'Stop {p}', canceled: 'Cancelled', skipped: 'Does not stop', added: 'Extra',
    onTime: 'on time', every: 'every {n} min', message: 'Message',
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
    wPlan: 'Door to door', wPlanText: 'Journeys between any stops or addresses, with live times, platforms and how full the trains are. Follow the whole trip and hear about it if a change gets tight.',
    inTime: '{x} in', atTime: '{x} at', m_walk: 'Leave', m_arrive: 'Arrive', walkFor: '{n} min walk to', getOff: 'Get off at', scheduled: 'scheduled', leaveIn: 'leave in {n} min', leaveNow: 'leave now', changeTime: '{n} min to change', direct: 'direct', change1: '1 change', changeN: '{n} changes', plan: 'Directions', from: 'From', to: 'To', swap: 'Swap', departAt: 'Leave', arriveBy: 'Arrive by', earlierTrips: 'Earlier journeys', laterTrips: 'Later journeys', recentTrips: 'Recent journeys',
    myPlaces: 'My places', addPlace: 'Add a place', editPlace: 'Edit place', placeName: 'Name', placeHome: 'Home', placeWork: 'Work', keep: 'Save', placeRemoved: '{x} removed', placeMax: 'You already have 30 places. Remove one first.', whereFrom: 'Where from?', whereTo: 'Where to?', placeHint: 'Stop, address or place', myPlace: 'My location', goThere: 'Go there', planEmpty: 'Choose where to go: a stop, an address or a place.',
    noPlans: 'No journey found.', planBusy: 'Too many searches right now. Try again in a minute.', planFailed: 'The journey planner is not answering. Try again in a moment.', planOff: 'The journey planner is not set up.',
    walkTo: 'Walk to {s}', changeAt: 'Change at {s}', needs: 'you need {n}', stay: 'Stay on board', broken: 'Connection at risk', missedChange: 'Connection missed',
    stops1: '1 stop', stopsN: '{n} stops', followJourney: 'Follow this journey', seeFollowed: 'Followed · View',
    platformUnknown: 'Its exact place is not known, this is the middle of the stop.', farAway: '{n} km from you', tapStation: 'Tap a stop to see the way', departures: 'Departures', whereIs: 'Where is {s}?', map: 'Map', close: 'Close', openMaps: 'Open in Maps', mapFailed: 'The map could not be loaded.', samePlace: 'Same platform, nothing to walk', wayUnknown: 'The exact way is not known. The line only shows the direction.', tapPlatform: 'Tap a platform to see the way', tapChange: 'Tap a change to see the way', tapStop: 'Tap your stop to see the way',
    w_stairs_up: 'Stairs up', w_stairs_down: 'Stairs down', w_escalator_up: 'Escalator up', w_escalator_down: 'Escalator down', w_ramp_up: 'Ramp up', w_ramp_down: 'Ramp down', w_lift: 'Lift',
    journeyFollowed: 'You’re following this journey', followed: 'Trip followed', saved: 'Saved', unfollowed: 'No longer followed', undo: 'Undo', undone: 'Back to how it was', view: 'View', notSaved: 'That didn’t work. Nothing was changed.', noPushYet: 'turn on notifications in Settings to get alerts',
    remindSet: 'reminder {n} min before', beforeLeaving: '{n} min before departure', beforeWalk: '{n} min before leaving', stopJourney: 'Stop following', journeyGone: 'This journey is no longer followed.', fromX: 'From {s}', arriveAt: 'Arrival {t}', arrivedT: 'Arrived {t}',
    takeSooner: 'Sooner', takeLater: 'Later', nowTaking: 'You’re now on the {l} at {t}', rideOff: '{l} cancelled',
    editTrip: 'Reschedule', adapt: 'Adapt', adaptLong: 'Find another way', adaptTitle: 'Update the journey?', wouldMiss: 'With the {l} at {t}, you would miss the connection at {s}.', wouldTight: 'With the {l} at {t}, you would have {n} min to change at {s}. You need about {m}.',
    searching: 'Looking for the best way…', noOther: 'No other way was found.', changed: 'new', laterBy: '{n} min later', soonerBy: '{n} min sooner', sameArrival: 'same arrival', updateTrip: 'Update the journey', onlyThis: 'Change only this one', tripUpdated: 'Journey updated', details: 'Details',
    load1: 'Plenty of seats', load2: 'Few seats left', load3: 'Standing room only', side_left: 'doors on the left', side_right: 'doors on the right', onBoard: 'On board',
    s_WR: 'Restaurant', s_MP: 'Snacks', s_FA: 'Family coach with playground', s_FZ: 'Family zone', s_RZ: 'Quiet zone (1st)', s_BZ: 'Business zone (1st)', s_FS: 'Free internet', s_NF: 'Step-free entry', s_PH: 'Steps at the door', s_VR: 'Bikes: reservation required', s_VB: 'Bikes: limited space', s_R: 'Seats can be reserved', s_FW: 'Photo compartment', s_FL: 'Train splits: check the destination on your coach', s_2: '2nd class only',
    allStops: 'All stops',
    lineOn: 'You’ll hear about disruptions on line {l}',
    lineOff: 'No more alerts for line {l}',
    pushAsk: 'Notifications are off on this phone.',
    moreOptions: 'More options',
    stopsBefore: '{n} earlier stops',
    
    toLast: 'Arrives at the last stop',
    m_train: 'Train', m_metro: 'Metro', m_tram: 'Tram', m_bus: 'Bus', m_boat: 'Boat', m_cable: 'Cable car',
  },
  fr: {
    follow: 'Mes trajets', followTrip: 'Suivre ce trajet', followThis: 'Suivre', cancel: 'Annuler', saveFollow: 'Suivre',
    boardAt: 'Je monte à', alightAt: 'Je descends à', remind: 'Me prévenir', repeat: 'Répéter', nowhere: 'Non précisé', never: 'Pas de rappel', before: '{n} min avant',
    once: 'Uniquement cette course. Choisissez des jours pour suivre ce départ chaque semaine.', weekly: 'Ce départ, chaque semaine aux jours choisis.',
    followedLines: 'Alertes de lignes', noTrips: 'Aucun trajet suivi. Ouvrez un départ ou cherchez un itinéraire, puis touchez « Suivre » : vous recevrez un rappel, puis les retards, changements de quai et suppressions.',
    noLines: 'Pour connaître les perturbations d’une ligne, ouvrez un arrêt, choisissez la ligne et touchez « Alertes ».',
    notifications: 'Notifications', turnOn: 'Activer', turnOff: 'Désactiver', pushOff: 'Désactivées sur ce téléphone.', pushOn: 'Activées sur ce téléphone.', pushDenied: 'Bloquées. Autorisez-les dans Réglages › Notifications › Slide.',
    pushInstall: 'Ajoutez d’abord Slide à l’écran d’accueil : l’iPhone n’autorise les notifications que pour les apps installées.', pushNone: 'Ce navigateur ne gère pas les notifications.',
    quiet: 'Pas d’alerte de ligne de 22:00 à 06:00', testPush: 'Envoyer un test', testSent: 'Envoyé. Il devrait apparaître en quelques secondes.', testFailed: 'Envoi impossible. Désactivez puis réactivez les notifications.',
    lineAlerts: 'Alertes', lineAlertsOn: 'Alertes activées', allGood: 'Aucune perturbation', copyLink: 'Copier le lien', linkCopied: 'Lien copié. Tout le monde peut l’ouvrir, jusqu’à une semaine après le trajet.', linkFailed: 'Le lien n’a pas pu être créé. Réessayez.', linkMax: 'Vous avez déjà 100 liens. Ils disparaissent une semaine après chaque trajet.', linkIs: 'Copiez ce lien :', linkGone: 'Ce lien a expiré ou n’existe pas.',
    everyDays: 'Chaque {d}', notRunning: 'Aucun prochain départ trouvé.', ended: 'Terminée', editFollow: 'Modifier l’arrêt ou les jours',
    offNext: 'Descendez au prochain arrêt', lastStop: 'Prochain arrêt : terminus', stopsLeft: 'encore {n} arrêts',
    after: 'Suivant', arrival: 'Arrivée', departure: 'Départ', missed: 'Manqué ? Prenez le suivant.', chooseStop: 'Choisir où je descends',
    welcome: 'Trains, métros, trams, bus et bateaux à chaque arrêt de Suisse, avec l’heure à laquelle ils partiront vraiment.',
    whoFor: 'L’app complète demande un compte. La démo est ouverte à tous.', rightNow: 'En ce moment à', sourceCode: 'Code source sur GitHub',
    wLive: 'En direct, à la minute près', wLiveText: 'Retards, changements de quai et suppressions, actualisés toutes les 30 secondes. Vous voyez aussi à combien d’arrêts se trouve votre bus.',
    wLate: 'Les retardataires restent affichés', wLateText: 'Un bus prévu il y a dix minutes et pas encore passé reste dans la liste. Vous pouvez aussi voir les départs précédents ou choisir une autre heure.',
    wFollow: 'Suivez votre course', wFollowText: 'Un rappel avant le départ, une alerte si quelque chose change, puis l’heure d’arrivée et le moment de descendre. Un geste suffit pour passer à la suivante.',
    wLines: 'Soyez averti des perturbations', wLinesText: 'Choisissez vos lignes et recevez une notification en cas de problème.',
    wYours: 'Vos arrêts à portée de main', wYoursText: 'Enregistrez vos favoris, trouvez les arrêts autour de vous et ajoutez Slide à l’écran d’accueil comme une app.',
    tryDemo: 'Essayer la démo', demoNote: 'Démo : départs en direct de quelques arrêts.', demoOnly: 'Cet arrêt ne fait pas partie de la démo. Connectez-vous pour voir tous les arrêts de Suisse.', demoStops: 'Arrêts',
    byTime: 'Trier par heure', byLine: 'Grouper par ligne',
    recent: 'Arrêts récents', results: 'Arrêts', min: 'min', walk: '{n} min à pied', away1: 'à 1 arrêt', awayN: 'à {n} arrêts',
    standing: 'À l’arrêt : {s}', waiting: 'Pas encore parti, départ de {s}', towards: 'Prochain arrêt : {s}', arrived: 'Course terminée', then: 'puis',
    colours: 'Couleurs des lignes :', late: '{n} min de retard', early: '{n} min d’avance',
    tagline: 'Les prochains départs, avec les vrais retards.', signIn: 'Se connecter',
    favorites: 'Favoris', nearby: 'À proximité', edit: 'Modifier', done: 'Terminé',
    noFavorites: 'Aucun favori. Ouvrez un arrêt et touchez l’étoile pour le retrouver ici.',
    useLocation: 'Afficher les arrêts autour de moi', locating: 'Recherche de votre position…',
    locationDenied: 'La localisation est désactivée pour cette app. Autorisez-la dans Réglages › Confidentialité › Service de localisation.',
    locationFailed: 'Position introuvable. Réessayez.', noNearby: 'Aucun arrêt à moins de 5 km.',
    search: 'Rechercher un arrêt', noResults: 'Aucun arrêt ne correspond à « {q} ».', settings: 'Réglages', back: 'Retour',
    chooseTime: 'Choisir la date et l’heure', slideTime: 'Glisser pour changer l’heure', lines: 'Lignes', direction: 'Direction',
    now: 'Maintenant', today: 'Aujourd’hui', yesterday: 'Hier', tomorrow: 'Demain', all: 'Tout', everyDirection: 'Toutes directions',
    earlier: 'Départs précédents', later: 'Départs suivants', noDepartures: 'Aucun départ trouvé.', loading: 'Chargement…',
    platform: 'Voie {p}', stopPoint: 'Quai {p}', canceled: 'Supprimé', skipped: 'Arrêt non desservi', added: 'Suppl.',
    onTime: 'à l’heure', every: 'toutes les {n} min', message: 'Message',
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
    wPlan: 'De porte à porte', wPlanText: 'Des trajets entre tous les arrêts et adresses, avec heures en direct, voies et affluence des trains. Suivez le trajet complet : vous êtes prévenu si une correspondance devient juste.',
    inTime: '{x} dans', atTime: '{x} à', m_walk: 'Partir', m_arrive: 'Arrivée', walkFor: '{n} min à pied jusqu’à', getOff: 'Descendre à', scheduled: 'prévu', leaveIn: 'partir dans {n} min', leaveNow: 'partir maintenant', changeTime: '{n} min pour changer', direct: 'direct', change1: '1 changement', changeN: '{n} changements', plan: 'Itinéraire', from: 'De', to: 'À', swap: 'Inverser', departAt: 'Départ', arriveBy: 'Arrivée', earlierTrips: 'Trajets précédents', laterTrips: 'Trajets suivants', recentTrips: 'Trajets récents',
    myPlaces: 'Mes lieux', addPlace: 'Ajouter un lieu', editPlace: 'Modifier le lieu', placeName: 'Nom', placeHome: 'Maison', placeWork: 'Travail', keep: 'Enregistrer', placeRemoved: '{x} retiré', placeMax: 'Vous avez déjà 30 lieux. Retirez-en un d’abord.', whereFrom: 'D’où partez-vous ?', whereTo: 'Où allez-vous ?', placeHint: 'Arrêt, adresse ou lieu', myPlace: 'Ma position', goThere: 'Y aller', planEmpty: 'Choisissez une destination : un arrêt, une adresse ou un lieu.',
    noPlans: 'Aucun trajet trouvé.', planBusy: 'Trop de recherches en ce moment. Réessayez dans une minute.', planFailed: 'Le calcul d’itinéraire ne répond pas. Réessayez dans un instant.', planOff: 'Le calcul d’itinéraire n’est pas configuré.',
    walkTo: 'À pied jusqu’à {s}', changeAt: 'Changement à {s}', needs: 'il en faut {n}', stay: 'Restez à bord', broken: 'Correspondance incertaine', missedChange: 'Correspondance manquée',
    stops1: '1 arrêt', stopsN: '{n} arrêts', followJourney: 'Suivre ce trajet', seeFollowed: 'Suivi · Voir',
    platformUnknown: 'L’endroit exact n’est pas connu, voici le milieu de l’arrêt.', farAway: 'À {n} km de vous', tapStation: 'Touchez un arrêt pour voir le chemin', departures: 'Départs', whereIs: 'Où est {s} ?', map: 'Carte', close: 'Fermer', openMaps: 'Ouvrir dans Plans', mapFailed: 'La carte n’a pas pu être chargée.', samePlace: 'Même quai, rien à marcher', wayUnknown: 'Le chemin exact n’est pas connu. La ligne montre seulement la direction.', tapPlatform: 'Touchez un quai pour voir le chemin', tapChange: 'Touchez un changement pour voir le chemin', tapStop: 'Touchez votre arrêt pour voir le chemin',
    w_stairs_up: 'Escalier, monter', w_stairs_down: 'Escalier, descendre', w_escalator_up: 'Escalator, monter', w_escalator_down: 'Escalator, descendre', w_ramp_up: 'Rampe, monter', w_ramp_down: 'Rampe, descendre', w_lift: 'Ascenseur',
    journeyFollowed: 'Vous suivez ce trajet', followed: 'Trajet suivi', saved: 'Enregistré', unfollowed: 'Suivi arrêté', undo: 'Annuler', undone: 'C’est comme avant', view: 'Voir', notSaved: 'Cela n’a pas fonctionné. Rien n’a été modifié.', noPushYet: 'activez les notifications dans les réglages pour être prévenu',
    remindSet: 'rappel {n} min avant', beforeLeaving: '{n} min avant le départ', beforeWalk: '{n} min avant de partir', stopJourney: 'Ne plus suivre', journeyGone: 'Ce trajet n’est plus suivi.', fromX: 'De {s}', arriveAt: 'Arrivée {t}', arrivedT: 'Arrivé à {t}',
    takeSooner: 'Plus tôt', takeLater: 'Plus tard', nowTaking: 'Vous prenez maintenant {l} à {t}', rideOff: '{l} supprimé',
    editTrip: 'Décaler', adapt: 'Adapter', adaptLong: 'Trouver une autre solution', adaptTitle: 'Adapter le trajet ?', wouldMiss: 'Avec {l} à {t}, vous manqueriez la correspondance à {s}.', wouldTight: 'Avec {l} à {t}, vous auriez {n} min pour changer à {s}. Il en faut environ {m}.',
    searching: 'Recherche de la meilleure solution…', noOther: 'Aucune autre solution trouvée.', changed: 'nouveau', laterBy: '{n} min plus tard', soonerBy: '{n} min plus tôt', sameArrival: 'même arrivée', updateTrip: 'Adapter le trajet', onlyThis: 'Changer seulement celui-ci', tripUpdated: 'Trajet mis à jour', details: 'Détails',
    load1: 'Beaucoup de places', load2: 'Peu de places', load3: 'Places debout uniquement', side_left: 'sortie à gauche', side_right: 'sortie à droite', onBoard: 'À bord',
    s_WR: 'Restaurant', s_MP: 'Snacks', s_FA: 'Voiture famille avec jeux', s_FZ: 'Zone famille', s_RZ: 'Zone silence (1re)', s_BZ: 'Zone affaires (1re)', s_FS: 'Internet gratuit', s_NF: 'Accès de plain-pied', s_PH: 'Marches à l’entrée', s_VR: 'Vélos : réservation obligatoire', s_VB: 'Vélos : places limitées', s_R: 'Places réservables', s_FW: 'Compartiment photo', s_FL: 'Train à plusieurs destinations : vérifiez votre voiture', s_2: '2e classe uniquement',
    allStops: 'Tous les arrêts',
    lineOn: 'Vous serez prévenu des perturbations de la ligne {l}',
    lineOff: 'Plus d’alertes pour la ligne {l}',
    pushAsk: 'Les notifications sont désactivées sur ce téléphone.',
    moreOptions: 'Plus d’options',
    stopsBefore: '{n} arrêts précédents',
    
    toLast: 'Arrivée au terminus',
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
export const weekday = fmt({ weekday: 'short', day: 'numeric', month: 'short' });
const iso = new Intl.DateTimeFormat('sv-SE', { timeZone: 'Europe/Zurich', year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' });
/** Short weekday names, Monday first. */
export const dayNames = () => Array.from({ length: 7 }, (_, i) => new Intl.DateTimeFormat(lang, { weekday: 'short', timeZone: 'UTC' }).format(Date.UTC(2024, 0, 1 + i)).replace('.', ''));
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
