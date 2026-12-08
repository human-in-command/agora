/*
 * Agora v2 — the user's interface, reactions-pure.js:
 * emoji reactions on a message. The palette, the "who reacted" text, the gesture of a click
 * on a pill, what can receive a reaction, the path of the action and the pills to redraw at
 * the thread heartbeat.
 *
 * The server returns, per message, its pills: `{emoji, libelle, count, mine, who: [{nom,
 * moi}]}` (domain/reactions.py), in palette order.
 *
 * Pure logic, no imports (neither DOM nor network): unit tests in
 * tests/front/reactions-680.test.mjs. Rendering: reactions.js.
 */

/** The historical palette of twelve, aligned with `domain/reactions.py`. */
import { tp } from './i18n-pure.js';
export const SET = [['👍', 'D’accord'], ['❤️', 'J’adore'], ['🎉', 'Bien joué'], ['👏', 'Bravo'],
  ['🙏', 'Merci'], ['✅', 'Validé'],
  ['👀', 'Je regarde'], ['🤔', 'À réfléchir'], ['🚀', 'Vas-y'], ['⚠️', 'Attention'],
  ['😕', 'Pas convaincu'], ['👎', 'Pas d’accord']];
export const LABELS = Object.fromEntries(SET);

/**
 * The enriched quick palette shown on clicking "React" (with 😘, 😂, 🔥, 🤯, 💡 right at
 * hand, followed by the "+" button that opens the full emoji picker).
 */
export const QUICK_SET = [
  ['👍', 'D’accord'], ['❤️', 'J’adore'], ['😘', 'Bisou'], ['😂', 'Mort de rire'], ['🔥', 'Canon'], ['🎉', 'Bien joué'],
  ['👏', 'Bravo'], ['🙏', 'Merci'], ['✅', 'Validé'], ['💡', 'Bonne idée'], ['🤯', 'Bluffant'], ['🚀', 'Vas-y'],
  ['👀', 'Je regarde'], ['🤔', 'À réfléchir'], ['😅', 'Oups'], ['⚠️', 'Attention'], ['😕', 'Pas convaincu'], ['👎', 'Pas d’accord'],
];

/**
 * Extended catalogue by categories (shared by message reactions AND the `😊` picker of the
 * chat writing area), with French quick-search keywords.
 */
export const CATEGORIES_EMOJIS = [
  {
    id: 'rire',
    titre: 'Rire, Bisous & Joie',
    items: [
      ['😂', 'Mort de rire', 'rire mdr lol drole blague larmes'],
      ['🤣', 'Plié de rire', 'rire mdr ptdr rofl blague'],
      ['😘', 'Bisou', 'bisou bisous kiss smack bise coeur amour'],
      ['🥰', 'Plein d’amour / Adorable', 'amour coeurs tendresse bisou adorable'],
      ['😍', 'Coup de cœur', 'amour yeux coeur fan'],
      ['😚', 'Petit bisou', 'bisou bisous bise yeux fermes'],
      ['😗', 'Bisou discret', 'bisou bisous siffler'],
      ['😙', 'Bisou souriant', 'bisou bisous sourire'],
      ['😆', 'Haha', 'rire sourire content'],
      ['😅', 'Sourire gêné / Oups', 'oups sueur rire ouf'],
      ['😊', 'Sourire', 'content gentil merci'],
      ['😄', 'Grand sourire', 'heureux joie'],
      ['😁', 'Rayonnant', 'sourire fier'],
      ['🥹', 'Ému', 'larme touchant merci'],
      ['🤩', 'Étoiles plein les yeux', 'waouh star impressionne'],
      ['🥳', 'Fête', 'celebration anniversaire victoire'],
      ['😎', 'Classe', 'cool lunettes boss'],
      ['😉', 'Clin d’œil', 'complice malin'],
      ['😋', 'Miam / Gourmand', 'langue delicieux'],
      ['😜', 'Clin d’œil langue', 'blague taquin'],
      ['🤪', 'Foufou', 'dingue délire'],
      ['🙃', 'Sourire inversé', 'ironie second degre'],
      ['😇', 'Ange', 'innocent sage'],
      ['🤗', 'Câlin', 'calin bienveillant accueil'],
    ],
  },
  {
    id: 'humeur',
    titre: 'Visages & Humeur',
    items: [
      ['🤔', 'À réfléchir', 'penser question doute'],
      ['🤯', 'Bluffant / Esprit soufflé', 'explosion cerveau dingue fou waouh'],
      ['😱', 'Choqué', 'peur surprise omg'],
      ['😮', 'Surpris', 'oh bouche'],
      ['😯', 'Bouche bée', 'surprise silence'],
      ['🫡', 'Bien reçu / Chef oui chef', 'salut respect ok mission'],
      ['🤫', 'Chut', 'secret silence discret'],
      ['🤭', 'Main devant la bouche', 'oups rire discret'],
      ['🧐', 'Monocle / Inspection', 'loupe detail curieux'],
      ['🤓', 'Geek / Intello', 'lunettes nerd'],
      ['🤨', 'Sceptique', 'sourcil doute'],
      ['😐', 'Neutre', 'bof poker'],
      ['😑', 'Blasé', 'sans voix'],
      ['😬', 'Grimace', 'aie tendu malaise'],
      ['🫠', 'Je fonds', 'fondre chaleur gene'],
      ['🙄', 'Yeux au ciel', 'soupir blase'],
      ['😮‍💨', 'Soupir / Ouf', 'soulagement souffle'],
      ['😴', 'Fatigué', 'dormir nuit zzz'],
      ['🥱', 'Bâillement', 'sommeil ennui'],
      ['😢', 'Triste', 'larme dommage'],
      ['😭', 'En larmes', 'pleurer trop triste rire'],
      ['😤', 'Déterminé / Agacé', 'vapeur effort'],
      ['😡', 'En colère', 'furieux rouge'],
      ['🤬', 'Gros mots', 'colere jurer'],
      ['🤒', 'Malade', 'fievre'],
      ['🤕', 'Bobo', 'pansement'],
      ['🥳', 'Célébration', 'fete chapeau'],
      ['💀', 'Mort (de rire)', 'crane squelette dead'],
      ['🤡', 'Clown', 'cirque blague'],
      ['👻', 'Fantôme', 'boo disparu'],
      ['👽', 'Alien', 'extraterrestre ovni'],
      ['👾', 'Space Invader', 'jeu arcade retro'],
    ],
  },
  {
    id: 'gestes',
    titre: 'Gestes & Personnes',
    items: [
      ['👍', 'D’accord', 'pouce oui ok top bien'],
      ['👎', 'Pas d’accord', 'pouce bas non bof'],
      ['👏', 'Bravo', 'applaudir felicitations'],
      ['🙌', 'Hourra', 'mains victoire genial'],
      ['🙏', 'Merci / S’il te plaît', 'priere gratitude svp'],
      ['🫶', 'Mains en cœur', 'amour merci coeur bisou'],
      ['🫂', 'Câlin', 'calin reconfort embrassade'],
      ['🤌', 'Chef’s kiss / Parfait', 'italien doigts bisou chef'],
      ['🤝', 'Deal / Accord', 'poignee main partenariat'],
      ['💪', 'Solide / Force', 'muscle fort courage'],
      ['👌', 'Parfait', 'ok nickel precis'],
      ['✌️', 'Victoire / Paix', 'deux v peace'],
      ['🤞', 'Doigts croisés', 'chance espoir'],
      ['🤟', 'Love / Rock', 'main amour'],
      ['🤘', 'Rock !', 'metal cornes'],
      ['🤙', 'Appelle-moi / Cool', 'shaka surf'],
      ['👋', 'Coucou', 'salut bonjour bye'],
      ['🫡', 'Salut', 'respect'],
      ['👆', 'Là-haut', 'doigt haut'],
      ['👇', 'Ici en bas', 'doigt bas'],
      ['👉', 'Par ici', 'doigt droite'],
      ['👈', 'Par là', 'doigt gauche'],
      ['✋', 'Stop / Main levée', 'halte'],
      ['🤜', 'Fist bump', 'poing'],
      ['👀', 'Je regarde', 'yeux voir oeil'],
      ['🤦', 'Facepalm', 'main visage boulette'],
      ['🤷', 'Je ne sais pas', 'haussement epaules bof'],
      ['🙇', 'Merci / Pardon', 'incliner'],
      ['🕺', 'Danse', 'fete disco'],
      ['💃', 'Danseuse', 'fete'],
      ['✍️', 'En train d’écrire', 'noter signer'],
      ['💅', 'Sans forcer / Vernis', 'facile classe'],
    ],
  },
  {
    id: 'energie',
    titre: 'Cœurs, Bisous & Énergie',
    items: [
      ['❤️', 'J’adore', 'coeur rouge amour'],
      ['💋', 'Gros bisou / Lèvres', 'bisou bisous kiss levres smack'],
      ['💌', 'Lettre d’amour', 'bisou lettre coeur message'],
      ['❤️‍🔥', 'Cœur enflammé', 'passion feu amour'],
      ['💖', 'Cœur étincelant', 'coeur amour brillant'],
      ['💗', 'Cœur grandissant', 'coeur tendresse'],
      ['💓', 'Cœur battant', 'coeur'],
      ['💞', 'Cœurs qui tournent', 'coeurs amour'],
      ['💕', 'Deux cœurs', 'coeurs amour bisou'],
      ['💘', 'Coup de foudre', 'coeur fleche'],
      ['💝', 'Cœur cadeau', 'coeur ruban'],
      ['💔', 'Cœur brisé', 'triste casse'],
      ['🧡', 'Cœur orange', 'coeur'],
      ['💛', 'Cœur jaune', 'coeur'],
      ['💚', 'Cœur vert', 'coeur'],
      ['💙', 'Cœur bleu', 'coeur'],
      ['💜', 'Cœur violet', 'coeur'],
      ['🤍', 'Cœur blanc', 'coeur'],
      ['🔥', 'Canon / En feu', 'flamme chaud top'],
      ['💯', '100 %', 'cent parfait total'],
      ['✨', 'Étincelles / Magique', 'propre neuf brillant'],
      ['⭐', 'Étoile', 'favori top'],
      ['🌟', 'Étoile brillante', 'super'],
      ['⚡', 'Éclair / Rapide', 'vitesse energie'],
      ['💥', 'Boum', 'impact explosion'],
      ['💫', 'Vertige / Étoile filante', 'etoile'],
      ['🌈', 'Arc-en-ciel', 'couleurs'],
      ['☀️', 'Soleil', 'beau temps'],
      ['🌙', 'Lune / Nuit', 'soir'],
      ['🎉', 'Bien joué / Confettis', 'fete bravo tadam'],
      ['🎊', 'Cotillons', 'fete'],
      ['🏆', 'Trophée / Champion', 'gagnant premier coupe'],
    ],
  },
  {
    id: 'animaux',
    titre: 'Animaux, Fête & Café',
    items: [
      ['😻', 'Chat amoureux', 'chat coeur amour'],
      ['😽', 'Chat bisou', 'chat bisou'],
      ['🐱', 'Chat', 'minou'],
      ['🐶', 'Chien', 'toutou'],
      ['🦊', 'Renard', 'malin'],
      ['🐻', 'Ours', 'nounours'],
      ['🐼', 'Panda', 'mignon'],
      ['🦁', 'Lion', 'roi fort'],
      ['🦄', 'Licorne', 'magique'],
      ['🐝', 'Abeille', 'travail'],
      ['🦋', 'Papillon', 'leger'],
      ['🐢', 'Tortue / Lent', 'lent doucement'],
      ['🐇', 'Lapin / Rapide', 'vite'],
      ['🦖', 'T-Rex', 'dinosaure'],
      ['🐙', 'Pieuvre / Multitâche', 'tentacules'],
      ['🌹', 'Rose', 'fleur amour'],
      ['🌸', 'Fleur de cerisier', 'fleur'],
      ['🍀', 'Trèfle à 4 feuilles', 'chance'],
      ['☕', 'Café', 'pause matin'],
      ['🍵', 'Thé', 'boisson'],
      ['🥐', 'Croissant', 'matin petit dej'],
      ['🍕', 'Pizza', 'repas'],
      ['🍔', 'Burger', 'repas'],
      ['🍟', 'Frites', 'repas'],
      ['🍿', 'Popcorn / Spectacle', 'cinema regarder'],
      ['🎂', 'Gâteau', 'anniversaire fete'],
      ['🍫', 'Chocolat', 'douceur'],
      ['🍺', 'Bière', 'apero'],
      ['🍻', 'Santé !', 'biere trinquer'],
      ['🥂', 'Champagne / Toast', 'trinquer victoire fete'],
      ['🍾', 'Bouteille de champagne', 'celebration'],
      ['🍷', 'Verre de vin', 'apero'],
    ],
  },
  {
    id: 'tech',
    titre: 'Tech, Travail & Symboles',
    items: [
      ['✅', 'Validé', 'coche vert fait ok'],
      ['❌', 'Refusé / Erreur', 'croix non ko'],
      ['⚠️', 'Attention', 'alerte danger warning'],
      ['🚀', 'Vas-y / Déploiement', 'fusee go lancement prod'],
      ['💡', 'Bonne idée', 'ampoule astuce eurêka'],
      ['🎯', 'Dans le mille', 'cible objectif precis'],
      ['💎', 'Pépite', 'diamant precieux'],
      ['🛠️', 'Outils / Chantier', 'bricolage fix maintenance'],
      ['⚙️', 'Engrenage / Réglage', 'config systeme'],
      ['🔧', 'Clé à molette', 'reparer'],
      ['🐛', 'Bug', 'insecte erreur'],
      ['🧹', 'Ménage / Nettoyage', 'balai propre'],
      ['📌', 'Épinglé', 'punaise important'],
      ['📎', 'Pièce jointe', 'trombone'],
      ['📝', 'Note / Brouillon', 'ecrire doc'],
      ['📚', 'Documentation', 'livres'],
      ['🔍', 'Loupe / Recherche', 'chercher audit'],
      ['🔒', 'Verrouillé / Sécurité', 'cadenas secret'],
      ['🔓', 'Déverrouillé', 'cadenas ouvert'],
      ['🔑', 'Clé', 'acces secret'],
      ['🛡️', 'Bouclier', 'protection securite'],
      ['📦', 'Paquet / Livraison', 'colis release docker'],
      ['🧪', 'Test / Expérience', 'labo tube'],
      ['📊', 'Métriques / Stats', 'graphique donnees'],
      ['📈', 'En hausse', 'croissance'],
      ['🧠', 'Cerveau / IA', 'intelligence reflexion'],
      ['🤖', 'Robot / Agent', 'ia bot'],
      ['💻', 'Ordinateur', 'code dev'],
      ['🎨', 'Design / Palette', 'art peinture da'],
      ['🎬', 'Action / Vidéo', 'cinema'],
      ['⏰', 'Réveil / Chrono', 'heure temps'],
      ['⏳', 'Sablier / En cours', 'attente patience'],
    ],
  },
];

export const ALL_LABELS = {
  ...LABELS,
  ...Object.fromEntries(QUICK_SET),
  ...Object.fromEntries(CATEGORIES_EMOJIS.flatMap((c) => c.items.map(([e, l]) => [e, l]))),
};

const LABEL_KEYS = {
  'D’accord': 'rx.e_ok',
  'J’adore': 'rx.e_love',
  'Bien joué': 'rx.e_gg',
  'Bravo': 'rx.e_bravo',
  'Merci': 'rx.e_thanks',
  'Validé': 'rx.e_valid',
  'Je regarde': 'rx.e_eyes',
  'À réfléchir': 'rx.e_think',
  'Vas-y': 'rx.e_go',
  'Attention': 'rx.e_warn',
  'Pas convaincu': 'rx.e_unsure',
  'Pas d’accord': 'rx.e_no',
  'Bisou': 'rx.e_kiss',
  'Mort de rire': 'rx.e_lol',
  'Canon': 'rx.e_fire',
  'Bonne idée': 'rx.e_idea',
  'Bluffant': 'rx.e_mindblown',
  'Oups': 'rx.e_oops',
  'Plié de rire': 'rx.e_rofl',
  'Plein d’amour / Adorable': 'rx.e_adorable',
  'Coup de cœur': 'rx.e_heart_eyes',
  'Petit bisou': 'rx.e_kiss_closed',
  'Bisou discret': 'rx.e_kiss_shy',
  'Bisou souriant': 'rx.e_kiss_smile',
  'Haha': 'rx.e_haha',
  'Sourire gêné / Oups': 'rx.e_sweat_smile',
  'Sourire': 'rx.e_smile',
  'Grand sourire': 'rx.e_grin',
  'Rayonnant': 'rx.e_beam',
  'Ému': 'rx.e_touched',
  'Étoiles plein les yeux': 'rx.e_star_struck',
  'Fête': 'rx.e_party',
  'Classe': 'rx.e_cool',
  'Clin d’œil': 'rx.e_wink',
  'Miam / Gourmand': 'rx.e_yum',
  'Clin d’œil langue': 'rx.e_wink_tongue',
  'Foufou': 'rx.e_zany',
  'Sourire inversé': 'rx.e_upside_down',
  'Ange': 'rx.e_angel',
  'Câlin': 'rx.e_hug',
  'Bluffant / Esprit soufflé': 'rx.e_mind_blown',
  'Choqué': 'rx.e_shocked',
  'Surpris': 'rx.e_surprised',
  'Bouche bée': 'rx.e_hushed',
  'Bien reçu / Chef oui chef': 'rx.e_salute_ok',
  'Chut': 'rx.e_shush',
  'Main devant la bouche': 'rx.e_hand_mouth',
  'Monocle / Inspection': 'rx.e_monocle',
  'Geek / Intello': 'rx.e_nerd',
  'Sceptique': 'rx.e_skeptical',
  'Neutre': 'rx.e_neutral',
  'Blasé': 'rx.e_unamused',
  'Grimace': 'rx.e_grimace',
  'Je fonds': 'rx.e_melting',
  'Yeux au ciel': 'rx.e_eyeroll',
  'Soupir / Ouf': 'rx.e_exhale',
  'Fatigué': 'rx.e_sleepy',
  'Bâillement': 'rx.e_yawn',
  'Triste': 'rx.e_sad',
  'En larmes': 'rx.e_crying',
  'Déterminé / Agacé': 'rx.e_huff',
  'En colère': 'rx.e_angry',
  'Gros mots': 'rx.e_swearing',
  'Malade': 'rx.e_sick',
  'Bobo': 'rx.e_hurt',
  'Célébration': 'rx.e_celebration',
  'Mort (de rire)': 'rx.e_skull',
  'Clown': 'rx.e_clown',
  'Fantôme': 'rx.e_ghost',
  'Alien': 'rx.e_alien',
  'Space Invader': 'rx.e_invader',
  'Hourra': 'rx.e_hooray',
  'Merci / S’il te plaît': 'rx.e_please',
  'Mains en cœur': 'rx.e_heart_hands',
  'Chef’s kiss / Parfait': 'rx.e_chefs_kiss',
  'Deal / Accord': 'rx.e_handshake',
  'Solide / Force': 'rx.e_muscle',
  'Parfait': 'rx.e_perfect',
  'Victoire / Paix': 'rx.e_victory',
  'Doigts croisés': 'rx.e_crossed',
  'Love / Rock': 'rx.e_love_rock',
  'Rock !': 'rx.e_rock',
  'Appelle-moi / Cool': 'rx.e_shaka',
  'Coucou': 'rx.e_wave',
  'Salut': 'rx.e_salute',
  'Là-haut': 'rx.e_up',
  'Ici en bas': 'rx.e_down',
  'Par ici': 'rx.e_right',
  'Par là': 'rx.e_left',
  'Stop / Main levée': 'rx.e_stop',
  'Fist bump': 'rx.e_fistbump',
  'Facepalm': 'rx.e_facepalm',
  'Je ne sais pas': 'rx.e_shrug',
  'Merci / Pardon': 'rx.e_bow',
  'Danse': 'rx.e_dance',
  'Danseuse': 'rx.e_dancer',
  'En train d’écrire': 'rx.e_writing',
  'Sans forcer / Vernis': 'rx.e_nails',
  'Gros bisou / Lèvres': 'rx.e_lips',
  'Lettre d’amour': 'rx.e_love_letter',
  'Cœur enflammé': 'rx.e_heart_fire',
  'Cœur étincelant': 'rx.e_sparkling_heart',
  'Cœur grandissant': 'rx.e_growing_heart',
  'Cœur battant': 'rx.e_beating_heart',
  'Cœurs qui tournent': 'rx.e_revolving_hearts',
  'Deux cœurs': 'rx.e_two_hearts',
  'Coup de foudre': 'rx.e_cupid',
  'Cœur cadeau': 'rx.e_gift_heart',
  'Cœur brisé': 'rx.e_broken_heart',
  'Cœur orange': 'rx.e_orange_heart',
  'Cœur jaune': 'rx.e_yellow_heart',
  'Cœur vert': 'rx.e_green_heart',
  'Cœur bleu': 'rx.e_blue_heart',
  'Cœur violet': 'rx.e_purple_heart',
  'Cœur blanc': 'rx.e_white_heart',
  'Canon / En feu': 'rx.e_on_fire',
  '100 %': 'rx.e_100',
  'Étincelles / Magique': 'rx.e_sparkles',
  'Étoile': 'rx.e_star',
  'Étoile brillante': 'rx.e_glowing_star',
  'Éclair / Rapide': 'rx.e_zap',
  'Boum': 'rx.e_boom',
  'Vertige / Étoile filante': 'rx.e_dizzy',
  'Arc-en-ciel': 'rx.e_rainbow',
  'Soleil': 'rx.e_sun',
  'Lune / Nuit': 'rx.e_moon',
  'Bien joué / Confettis': 'rx.e_confetti',
  'Cotillons': 'rx.e_confetti_ball',
  'Trophée / Champion': 'rx.e_trophy',
  'Chat amoureux': 'rx.e_heart_cat',
  'Chat bisou': 'rx.e_kiss_cat',
  'Chat': 'rx.e_cat',
  'Chien': 'rx.e_dog',
  'Renard': 'rx.e_fox',
  'Ours': 'rx.e_bear',
  'Panda': 'rx.e_panda',
  'Lion': 'rx.e_lion',
  'Licorne': 'rx.e_unicorn',
  'Abeille': 'rx.e_bee',
  'Papillon': 'rx.e_butterfly',
  'Tortue / Lent': 'rx.e_turtle',
  'Lapin / Rapide': 'rx.e_rabbit',
  'T-Rex': 'rx.e_trex',
  'Pieuvre / Multitâche': 'rx.e_octopus',
  'Rose': 'rx.e_rose',
  'Fleur de cerisier': 'rx.e_blossom',
  'Trèfle à 4 feuilles': 'rx.e_clover',
  'Café': 'rx.e_coffee',
  'Thé': 'rx.e_tea',
  'Croissant': 'rx.e_croissant',
  'Pizza': 'rx.e_pizza',
  'Burger': 'rx.e_burger',
  'Frites': 'rx.e_fries',
  'Popcorn / Spectacle': 'rx.e_popcorn',
  'Gâteau': 'rx.e_cake',
  'Chocolat': 'rx.e_chocolate',
  'Bière': 'rx.e_beer',
  'Santé !': 'rx.e_cheers',
  'Champagne / Toast': 'rx.e_toast',
  'Bouteille de champagne': 'rx.e_champagne',
  'Verre de vin': 'rx.e_wine',
  'Refusé / Erreur': 'rx.e_cross',
  'Vas-y / Déploiement': 'rx.e_deploy',
  'Dans le mille': 'rx.e_bullseye',
  'Pépite': 'rx.e_gem',
  'Outils / Chantier': 'rx.e_tools',
  'Engrenage / Réglage': 'rx.e_gear',
  'Clé à molette': 'rx.e_wrench',
  'Bug': 'rx.e_bug',
  'Ménage / Nettoyage': 'rx.e_broom',
  'Épinglé': 'rx.e_pin',
  'Pièce jointe': 'rx.e_clip',
  'Note / Brouillon': 'rx.e_memo',
  'Documentation': 'rx.e_books',
  'Loupe / Recherche': 'rx.e_search',
  'Verrouillé / Sécurité': 'rx.e_lock',
  'Déverrouillé': 'rx.e_unlock',
  'Clé': 'rx.e_key',
  'Bouclier': 'rx.e_shield',
  'Paquet / Livraison': 'rx.e_pkg',
  'Test / Expérience': 'rx.e_test',
  'Métriques / Stats': 'rx.e_metrics',
  'En hausse': 'rx.e_chart_up',
  'Cerveau / IA': 'rx.e_brain',
  'Robot / Agent': 'rx.e_robot',
  'Ordinateur': 'rx.e_laptop',
  'Design / Palette': 'rx.e_palette',
  'Action / Vidéo': 'rx.e_clapper',
  'Réveil / Chrono': 'rx.e_alarm',
  'Sablier / En cours': 'rx.e_hourglass',
};
const CATEGORY_KEYS = {
  rire: 'rx.cat_rire', humeur: 'rx.cat_humeur', gestes: 'rx.cat_gestes',
  energie: 'rx.cat_energie', animaux: 'rx.cat_animaux', tech: 'rx.cat_tech',
};

/** Label of an emoji in the active language. */
export function emojiLabel(emoji, fallbackFold) {
  if (fallbackFold && LABEL_KEYS[fallbackFold]) return tp(LABEL_KEYS[fallbackFold]);
  const fr = ALL_LABELS[emoji];
  if (fr && LABEL_KEYS[fr]) return tp(LABEL_KEYS[fr]);
  return fallbackFold || fr || emoji;
}


/**
 * Checks on the client side that a string is a single Unicode emoji (to also allow pasting
 * or typing any emoji of the system keyboard in the picker's search bar).
 */
export function isSingleEmojiClient(s) {
  if (typeof s !== 'string') return false;
  const t = s.trim();
  if (!t || t.length > 16) return false;
  if (typeof Intl !== 'undefined' && Intl.Segmenter) {
    const segs = [...new Intl.Segmenter('fr', { granularity: 'grapheme' }).segment(t)];
    if (segs.length !== 1) return false;
  }
  return /\p{Extended_Pictographic}/u.test(t);
}

function normalizeEmojiSearch(s) {
  return String(s || '')
    .normalize('NFKD')
    .replace(/[\u0300-\u036f]/g, '')
    .toLowerCase()
    .trim();
}

/**
 * Filters emoji categories by French keyword (or returns all categories if the query is
 * empty). If the user pastes or types any Unicode emoji directly (even outside the
 * catalogue), it is offered first so that one can react with 100% of Unicode! Pure.
 */
export function filterEmojis(query) {
  const raw = String(query || '').trim();
  const translateCategory = (cat, items) => ({
    id: cat.id,
    titre: CATEGORY_KEYS[cat.id] ? tp(CATEGORY_KEYS[cat.id]) : cat.titre,
    items: items.map(([e, lib, keys]) => [e, emojiLabel(e, lib), keys]),
  });
  if (!raw) return CATEGORIES_EMOJIS.map((c) => translateCategory(c, c.items));
  const q = normalizeEmojiSearch(raw);
  const words = q.split(/\s+/).filter(Boolean);
  const out = [];
  for (const cat of CATEGORIES_EMOJIS) {
    const items = cat.items.filter(([e, lib, keys]) => {
      const tr = emojiLabel(e, lib);
      const hay = normalizeEmojiSearch(`${e} ${lib} ${tr} ${keys || ''}`);
      return words.every((m) => hay.includes(m));
    });
    if (items.length) out.push(translateCategory(cat, items));
  }
  const already = out.some((c) => c.items.some(([e]) => e === raw));
  if (!already && isSingleEmojiClient(raw)) {
    out.unshift({
      id: 'direct',
      titre: tp('rx.cat_direct'),
      items: [[raw, emojiLabel(raw, raw), '']],
    });
  }
  return out;
}

/**
 * Inserts `ajout` into `texte` at the selection `[debut, fin]` and returns `{ valeur,
 * curseur }`. Pure.
 */
export function insertAtCursor(text, start, end, addition) {
  const s = String(text || '');
  const a = String(addition || '');
  const d = Number.isFinite(start) ? Math.max(0, Math.min(s.length, start)) : s.length;
  const f = Number.isFinite(end) ? Math.max(d, Math.min(s.length, end)) : d;
  const value = s.slice(0, d) + a + s.slice(f);
  return { valeur: value, curseur: d + a.length };
}

/** Who reacted, readable: "You" for oneself, in order of setting. */
export function whoText(p) {
  const names = ((p && p.who) || []).map((w, i) => (w.me ? tp(i ? 'rx.you_low' : 'rx.you_cap') : w.name));
  if (names.length < 2) return names[0] || '';
  return `${names.slice(0, -1).join(', ')} ${tp('rx.and')} ${names[names.length - 1]}`;
}

/** The tooltip of a pill: who, the label, what a click does. */
export function bubble(p) {
  return { qui: whoText(p), libelle: emojiLabel(p.emoji, p.label),
    aide: tp(p.mine ? 'rx.click_remove' : 'rx.click_add') };
}

/** The accessible name of a pill (screen reader, `aria-label`). */
export function tagLabel(p) {
  const b = bubble(p);
  return `${b.libelle}, ${p.count} : ${b.qui}. ${b.aide}`;
}

/** A click on `emoji`: "remove" if one set it, else "set". */
export function action(pills, emoji) {
  const p = (pills || []).find((x) => x.emoji === emoji);
  return p && p.mine ? 'retirer' : 'poser';
}

/** The emojis one set oneself (marked in the palette). */
export function setOnes(pills) {
  return (pills || []).filter((p) => p.mine).map((p) => p.emoji);
}

/**
 * A message that receives a reaction: from an author (not an Agora line nor a local-first
 * send not yet persisted), of a known thread, neither erased nor hidden.
 */
export function canReact(m) {
  return !!(m && !m._local && m.thread_id != null && m.author && m.kind !== 'system'
    && !m.deleted && !m.hidden);
}

/** The route of the action: PUT sets, DELETE removes. */
export function reactionPath(tid, mid, emoji) {
  return `/api/v3/ui/threads/${tid}/messages/${mid}/reactions/${encodeURIComponent(emoji)}`;
}

/** The fingerprint of a message's pills: what, if it changes, is redrawn. */
export function fingerprint(pills) {
  return (pills || []).map((p) => `${p.emoji}${p.count}${p.mine ? '*' : ''}:${
    (p.who || []).map((w) => w.name).join(',')}`).join('|');
}

/**
 * At the thread heartbeat: `affiches` (id -> signature of the messages on screen), `carte`
 * (id -> pills, the whole thread, returned by the server). Returns the ids, increasing,
 * whose pills change (absent from the map: empty).
 */
export function toRedraw(displayed, card) {
  const out = [];
  for (const [id, sig] of displayed) {
    if (fingerprint((card || {})[id]) !== sig) out.push(id);
  }
  return out.sort((a, b) => a - b);
}

/**
 * Computes fixed viewport coordinates (`top`, `left`, `placement`) for the emoji
 * reaction palette popover anchored to a trigger button. Places the popover below
 * the trigger when space permits, flips it above when near the bottom viewport
 * edge, and clamps both axes inside the viewport with `padding`. Pure.
 */
export function computePalettePosition(
  anchorRect,
  paletteSize,
  viewport,
  { gap = 6, padding = 8, align = 'right' } = {},
) {
  const width = Math.max(0, Number(paletteSize && paletteSize.width) || 0);
  const height = Math.max(0, Number(paletteSize && paletteSize.height) || 0);
  const vw = Math.max(0, Number(viewport && viewport.width) || 0);
  const vh = Math.max(0, Number(viewport && viewport.height) || 0);
  const aTop = Number(anchorRect && anchorRect.top) || 0;
  const aBottom = Number(anchorRect && anchorRect.bottom) || 0;
  const aLeft = Number(anchorRect && anchorRect.left) || 0;
  const aRight = Number(anchorRect && anchorRect.right) || 0;

  const preferredLeft = align === 'left' ? aLeft : aRight - width;
  const maxLeft = Math.max(padding, vw - width - padding);
  const left = Math.max(padding, Math.min(preferredLeft, maxLeft));

  const belowTop = aBottom + gap;
  const aboveTop = aTop - gap - height;
  const spaceBelow = vh - padding - belowTop;
  const spaceAbove = (aTop - gap) - padding;
  const maxTop = Math.max(padding, vh - height - padding);

  let top;
  let placement;
  if (belowTop + height <= vh - padding) {
    top = Math.max(padding, belowTop);
    placement = 'below';
  } else if (aboveTop >= padding || spaceAbove > spaceBelow) {
    top = Math.max(padding, Math.min(aboveTop, maxTop));
    placement = 'above';
  } else {
    top = Math.max(padding, Math.min(belowTop, maxTop));
    placement = 'below';
  }

  return { top, left, placement };
}
