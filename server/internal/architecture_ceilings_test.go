package internal_test

import (
	"fmt"
	"go/ast"
	"go/token"
	"strings"
	"testing"
	"unicode"
)

const maxFunctionLines = 120

// frenchIdentifierWords is a closed list of unambiguously French words (not
// valid English words or common technical abbreviations) used to freeze and
// ratchet down legacy French identifiers in Go production code.
var frenchIdentifierWords = map[string]bool{
	"accueil": true, "actif": true, "actifs": true, "afficher": true, "ajout": true, "ajouter": true,
	"alerte": true, "alertes": true, "ancien": true, "ancienne": true, "annuler": true, "apercu": true,
	"appel": true, "appels": true, "attente": true, "aucun": true, "aucune": true, "auteur": true,
	"autres": true, "avant": true, "avec": true, "avis": true,
	"barre": true, "bascule": true, "basculer": true, "besoin": true, "bienvenue": true, "blocs": true,
	"boite": true, "bordure": true, "bouton": true, "boutons": true, "brouillon": true, "brouillons": true,
	"cacher": true, "cadre": true, "calculer": true, "carte": true, "cartes": true, "categorie": true,
	"champ": true, "champs": true, "charger": true, "chargement": true, "chemin": true, "chemins": true,
	"chercher": true, "choix": true, "cible": true, "cibles": true, "cle": true, "cles": true,
	"clore": true, "cloture": true, "colonne": true, "colonnes": true, "commande": true, "commandes": true,
	"compte": true, "comptes": true, "connecte": true, "connecteur": true, "connecteurs": true,
	"connexion": true, "contenu": true, "contenus": true, "couleur": true, "couleurs": true,
	"courant": true, "courriel": true, "cout": true, "couts": true, "creer": true, "critere": true, "criteres": true,
	"debut": true, "decalage": true, "deconnexion": true, "defaut": true, "defiler": true, "defilement": true,
	"delai": true, "demande": true, "demandes": true, "demander": true, "demarrage": true, "demarrer": true,
	"depasse": true, "deplacer": true, "depot": true, "depots": true, "dernier": true, "derniere": true,
	"destinataire": true, "destinataires": true, "deverrouiller": true, "disponible": true, "disponibles": true,
	"donnee": true, "donnees": true, "dossier": true, "dossiers": true, "droit": true, "droits": true, "duree": true,
	"echec": true, "echecs": true, "ecran": true, "ecrans": true, "ecrire": true, "ecriture": true,
	"effacer": true, "emetteur": true, "emplacement": true, "enregistrer": true, "entree": true, "entrees": true,
	"envoyer": true, "envoi": true, "epingle": true, "epingler": true, "equipe": true, "equipes": true,
	"erreur": true, "erreurs": true, "espace": true, "espaces": true, "essai": true, "etat": true, "etats": true,
	"etiquette": true, "etiquettes": true, "evenement": true, "evenements": true, "expediteur": true,
	"fenetre": true, "fenetres": true, "ferme": true, "fermer": true, "fermeture": true, "feuille": true,
	"fiche": true, "fiches": true, "fichier": true, "fichiers": true, "fil": true, "fils": true,
	"filtre": true, "filtres": true, "filtrer": true, "fleche": true, "formulaire": true,
	"fournisseur": true, "fournisseurs": true,
	"garde": true, "garder": true, "gauche": true, "generer": true, "gestion": true, "grille": true,
	"groupe": true, "groupes": true, "grouper": true, "guichet": true,
	"hauteur": true, "heure": true, "heures": true, "historique": true, "hors": true, "hote": true, "hotes": true,
	"humain": true, "humains": true,
	"icone": true, "icones": true, "identifiant": true, "identifiants": true, "identite": true, "identites": true,
	"inconnu": true, "inconnue": true, "indice": true, "initialiser": true, "inscrire": true, "interdit": true,
	"jauge": true, "jauges": true, "jeton": true, "jetons": true, "joindre": true, "jour": true, "jours": true,
	"lancement": true, "lancer": true, "langue": true, "langues": true, "largeur": true,
	"lecteur": true, "lecture": true, "legende": true, "libelle": true, "libelles": true,
	"liens": true, "ligne": true, "lignes": true, "limite": true, "limites": true, "lire": true,
	"liste": true, "listes": true, "lister": true, "livraison": true, "livrer": true,
	"marge": true, "marque": true, "marquer": true, "marqueur": true, "masquer": true,
	"membre": true, "membres": true, "memoire": true, "mesure": true, "mesurer": true,
	"metrique": true, "metriques": true, "mettre": true, "milieu": true, "modele": true, "modeles": true,
	"mois": true, "montrer": true, "mots": true,
	"naviguer": true, "nettoyer": true, "niveau": true, "niveaux": true, "noeud": true, "noeuds": true,
	"nom": true, "noms": true, "nombre": true, "nonlu": true, "nonlus": true, "nouveau": true, "nouvelle": true,
	"numero": true,
	"objet": true, "objets": true, "obtenir": true, "onglet": true, "onglets": true, "ordre": true,
	"outil": true, "outils": true, "ouvert": true, "ouverte": true, "ouverts": true, "ouvrir": true,
	"panneau": true, "panneaux": true, "paquet": true, "parametre": true, "parametres": true,
	"partage": true, "partager": true, "partages": true, "passerelle": true, "periode": true, "permis": true,
	"personne": true, "personnes": true, "plafond": true, "plafonds": true, "plage": true, "plein": true,
	"poids": true, "portee": true, "poste": true, "postes": true, "pour": true, "precedente": true, "prefixe": true,
	"premier": true, "premiere": true, "preuve": true, "priorite": true, "prive": true, "privee": true,
	"prochain": true, "prochaine": true, "profil": true, "profils": true, "projet": true, "projets": true,
	"propos": true, "publier": true, "puce": true, "puces": true,
	"quitter": true,
	"rafraichir": true, "raison": true, "raisons": true, "rappel": true, "rappels": true,
	"recevoir": true, "recherche": true, "rechercher": true, "recu": true, "recus": true,
	"reduire": true, "reduit": true, "refus": true, "refuser": true, "reglage": true, "reglages": true,
	"regle": true, "regles": true, "rejoindre": true, "relais": true, "releve": true, "releves": true,
	"remarque": true, "remarques": true, "remplacer": true, "rendu": true, "renommer": true, "renvoyer": true,
	"repertoire": true, "repondre": true, "reponse": true, "reponses": true, "reprendre": true,
	"requete": true, "requetes": true, "reseau": true, "restant": true, "restants": true, "restaurer": true,
	"resultat": true, "resultats": true, "retirer": true, "retour": true, "reussi": true,
	"reveil": true, "reveils": true, "reveiller": true, "revoquer": true, "ruban": true,
	"saisie": true, "saisir": true, "sans": true, "sauvegarde": true, "sauvegarder": true,
	"seconde": true, "secondes": true, "selectionner": true, "semaine": true, "separateur": true,
	"serveur": true, "serveurs": true, "seuil": true, "seuils": true, "sigle": true, "signe": true, "signes": true,
	"silencieux": true, "sombre": true, "sommaire": true, "sortie": true, "sourdine": true, "sous": true,
	"statut": true, "statuts": true, "suivant": true, "suivante": true, "suivi": true, "suivre": true,
	"sujet": true, "sujets": true, "supprimer": true, "systeme": true,
	"tableau": true, "tache": true, "taches": true, "taille": true, "teinte": true, "teintes": true,
	"telecharger": true, "telechargement": true, "telemetrie": true, "temps": true, "terminer": true,
	"texte": true, "textes": true, "tiroir": true, "titre": true, "titres": true, "toile": true,
	"touche": true, "touches": true, "tous": true, "tout": true, "toutes": true, "traduire": true,
	"traduction": true, "traiter": true, "travail": true, "travaille": true, "travailler": true,
	"trier": true, "trouver": true, "tuile": true, "tuiles": true,
	"unite": true, "unites": true, "utilisateur": true, "utilisateurs": true,
	"valeur": true, "valeurs": true, "valide": true, "valider": true, "veille": true, "verifier": true,
	"verrou": true, "verrouiller": true, "vide": true, "vider": true, "visibilite": true,
	"visionneuse": true, "visite": true, "voir": true, "voisinage": true, "volet": true, "volets": true,
	"vue": true, "vues": true,
}

// longestFunction returns the name, 1-based starting line, and total line span
// (inclusive of the signature and closing brace) of the longest declared
// function or method in file.
func longestFunction(fileSet *token.FileSet, file *ast.File) (string, int, int) {
	var bestName string
	var bestStart int
	var bestLines int
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		start := fileSet.Position(fn.Pos()).Line
		end := fileSet.Position(fn.End()).Line
		span := end - start + 1
		if span > bestLines {
			bestLines = span
			bestStart = start
			bestName = fn.Name.Name
		}
	}
	return bestName, bestStart, bestLines
}

// splitIdentifierWords splits a snake_case or camelCase identifier into
// lowercase word segments.
func splitIdentifierWords(ident string) []string {
	var words []string
	for _, part := range strings.Split(ident, "_") {
		if part == "" {
			continue
		}
		runes := []rune(part)
		start := 0
		for i := 1; i < len(runes); i++ {
			prevLower := unicode.IsLower(runes[i-1])
			curUpper := unicode.IsUpper(runes[i])
			nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
			if (prevLower && curUpper) || (unicode.IsUpper(runes[i-1]) && curUpper && nextLower) {
				words = append(words, strings.ToLower(string(runes[start:i])))
				start = i
			}
		}
		words = append(words, strings.ToLower(string(runes[start:])))
	}
	return words
}

// isFrenchIdentifier reports whether an identifier introduces a non-ASCII rune
// or contains a word from frenchIdentifierWords.
func isFrenchIdentifier(name string) bool {
	if name == "" || name == "_" {
		return false
	}
	for _, r := range name {
		if r > unicode.MaxASCII {
			return true
		}
	}
	for _, word := range splitIdentifierWords(name) {
		if frenchIdentifierWords[word] {
			return true
		}
	}
	return false
}

// countFrenchIdentifiers counts declared identifiers (functions, types,
// constants, variables, struct fields, interface methods, parameters, and
// short variable definitions) whose name is French or non-ASCII. Comments and
// string literals are never inspected.
func countFrenchIdentifiers(file *ast.File) int {
	count := 0
	ast.Inspect(file, func(node ast.Node) bool {
		var idents []*ast.Ident
		switch x := node.(type) {
		case *ast.FuncDecl:
			idents = append(idents, x.Name)
		case *ast.TypeSpec:
			idents = append(idents, x.Name)
		case *ast.ValueSpec:
			idents = append(idents, x.Names...)
		case *ast.Field:
			idents = append(idents, x.Names...)
		case *ast.AssignStmt:
			if x.Tok == token.DEFINE {
				for _, lhs := range x.Lhs {
					if id, ok := lhs.(*ast.Ident); ok {
						idents = append(idents, id)
					}
				}
			}
		case *ast.RangeStmt:
			if x.Tok == token.DEFINE {
				if id, ok := x.Key.(*ast.Ident); ok {
					idents = append(idents, id)
				}
				if id, ok := x.Value.(*ast.Ident); ok {
					idents = append(idents, id)
				}
			}
		}
		for _, id := range idents {
			if id != nil && isFrenchIdentifier(id.Name) {
				count++
			}
		}
		return true
	})
	return count
}

func TestLongestFunction(t *testing.T) {
	t.Parallel()
	src := "package p\n\nfunc short() {\n\t_ = 1\n}\n\nfunc longer() {\n" +
		strings.Repeat("\t_ = 1\n", 10) + "}\n"
	fileSet, file, err := parseGoFile("sample.go", []byte(src))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	name, start, lines := longestFunction(fileSet, file)
	if name != "longer" || start != 7 || lines != 12 {
		t.Fatalf("longestFunction() = (%q, %d, %d), want (\"longer\", 7, 12)", name, start, lines)
	}
}

func TestGateFunctionLengthRatchet(t *testing.T) {
	t.Parallel()
	makeFunc := func(bodyLines int) string {
		return "package connector\n\nfunc work() {\n" + strings.Repeat("\t_ = 1\n", bodyLines) + "}\n"
	}
	// A function with 118 body lines spans 120 lines total (signature + 118 + brace).
	t.Run("new file at 120 lines passes", func(t *testing.T) {
		t.Parallel()
		root, base := seedTree(t)
		writeSource(t, root, "connector/ok.go", makeFunc(118))
		expectPass(t, checkArchitecture(root, base))
	})
	t.Run("new file over 120 lines fails", func(t *testing.T) {
		t.Parallel()
		root, base := seedTree(t)
		writeSource(t, root, "connector/too_long.go", makeFunc(119))
		expectFailure(t, checkArchitecture(root, base), fmt.Sprintf("maximum %d", maxFunctionLines))
	})
	t.Run("legacy long function frozen, shrink passes, grow fails", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		writeSource(t, root, "connector/legacy.go", makeFunc(130))
		base := snapshotBaseline(t, root)
		expectPass(t, checkArchitecture(root, base))

		writeSource(t, root, "connector/legacy.go", makeFunc(125))
		expectPass(t, checkArchitecture(root, base))

		writeSource(t, root, "connector/legacy.go", makeFunc(131))
		expectFailure(t, checkArchitecture(root, base), "exceeds frozen baseline")
	})
}

func TestCountFrenchIdentifiers(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		src  string
		want int
	}{
		{"english only", "package p\n\ntype ThreadView struct { Title string }\nfunc loadThreads(count int) { items := count; _ = items }\n", 0},
		{"english words resembling french", "package p\n\nfunc modelSelection(inviter string, copier int, modifier rune) { vers := copier; _ = vers }\n", 0},
		{"french func and struct field", "package p\n\ntype View struct { Titre string }\nfunc envoyerSignal() {}\n", 2},
		{"french short var decl", "package p\n\nfunc f() { statut := 200; _ = statut }\n", 1},
		{"camelCase french segment", "package p\n\nfunc f() { evReveil := true; _ = evReveil }\n", 1},
		{"snake_case french segment", "package p\n\nvar raw_blocs int\n", 1},
		{"non-ascii identifier", "package p\n\nvar état int\n", 1},
		{"comments and strings ignored", "package p\n\n// titre raison statut\nvar msg = \"bonjour titre raison\"\n", 0},
		{"selector reference not counted", "package p\n\nfunc f(v struct{ Title string }) { _ = v.Title }\n", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := countFrenchIdentifiers(parseSnippet(t, tc.src)); got != tc.want {
				t.Fatalf("countFrenchIdentifiers() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestGateFrenchIdentifiersRatchet(t *testing.T) {
	t.Parallel()
	const oneFrench = "package connector\n\nfunc envoyerSignal() {}\n"
	const twoFrench = "package connector\n\nfunc envoyerSignal() { statut := 1; _ = statut }\n"
	const englishOnly = "package connector\n\nfunc sendSignal() { status := 1; _ = status }\n"

	t.Run("new file with english passes", func(t *testing.T) {
		t.Parallel()
		root, base := seedTree(t)
		writeSource(t, root, "connector/clean.go", englishOnly)
		expectPass(t, checkArchitecture(root, base))
	})
	t.Run("new file with french identifier fails", func(t *testing.T) {
		t.Parallel()
		root, base := seedTree(t)
		writeSource(t, root, "connector/french.go", oneFrench)
		expectFailure(t, checkArchitecture(root, base), "French identifier")
	})
	t.Run("legacy file shrink passes and grow fails", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		writeSource(t, root, "connector/legacy.go", oneFrench)
		base := snapshotBaseline(t, root)
		expectPass(t, checkArchitecture(root, base))

		writeSource(t, root, "connector/legacy.go", englishOnly)
		expectPass(t, checkArchitecture(root, base))

		writeSource(t, root, "connector/legacy.go", twoFrench)
		expectFailure(t, checkArchitecture(root, base), "exceeds baseline 1")
	})
}
