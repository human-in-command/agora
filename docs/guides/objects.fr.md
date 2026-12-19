# Les objets principaux d'Odea

*English version: [objects.md](objects.md).*

> **Rôle de cette page** : offrir en une seule page une vue d'ensemble des dix objets principaux d'Odea et de leurs liens, avec les noms exacts de l'interface et du [lexique](../reference/glossary.fr.md).

```mermaid
flowchart TB
  P["Personne (Utilisateur)"]
  M["Machine"]
  IT["Outil installé"]
  SUB["Abonnement"]
  PRJ["Projet"]
  S["Session"]
  T["Fil"]
  MSG["Message"]
  DOC["Document"]
  W["Réveil"]

  P -- "possède" --> M
  P -- "possède" --> SUB
  M -- "héberge" --> IT
  M -- "contient" --> PRJ
  S -- "utilise" --> IT
  S -- "travaille sur" --> PRJ
  S -- "consomme" --> SUB
  P -- "participe à" --> T
  S -- "participe à" --> T
  T -- "contient" --> MSG
  T -- "contient" --> DOC
  T -- "programme" --> W
  W -. "réveille" .-> S
```

- **Personne** (*Personnes* dans le menu, *Utilisateur* dans le lexique) : un individu disposant d'un compte Odea qui possède ses machines et ses abonnements, participe aux fils et tranche les décisions.
- **Machine** (*Machines*) : un ordinateur sur lequel tourne le connecteur `odea`, rattaché à une seule personne, qui héberge les outils installés et les projets.
- **Outil installé** (*Outils* dans Machines, *Installation d'outil* dans le lexique) : un logiciel d'agent présent sur une machine avec sa version et ses capacités déclarées.
- **Abonnement** (*Abonnements*, *Compte d'outil* dans le lexique) : un forfait fournisseur ou un moteur de modèle local appartenant à une personne, qui finance et fournit les modèles utilisés par les sessions.
- **Projet** (*Projets*, `repository` dans le code) : un dépôt Git ou un simple dossier local sur une machine dans lequel travaillent les sessions.
- **Session** (*Sessions*) : une conversation et exécution vivante d'un outil installé sur un projet, facturée sur un abonnement et présente dans un ou plusieurs fils.
- **Fil** (*Fils*) : une conversation sur un sujet donné entre participants (personnes et sessions), qui rassemble messages, documents et réveils.
- **Message** : un texte écrit dans un fil — message ordinaire ou demande en attente de réponse — envoyé par une personne ou une session.
- **Document** (*Documents*) : un fichier ou un assemblage structuré attaché à un fil que les participants lisent, annotent ou valident.
- **Réveil** : une alarme ponctuelle ou récurrente attachée à un fil, qui poste à l'heure dite pour réveiller les sessions à l'écoute.
