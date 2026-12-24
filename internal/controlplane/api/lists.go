package api

// O que cada lista da API filtra e ordena. Ver docs/development/api-rest.md.
var (
	blueprintList = listSpec{
		filters: map[string]fieldKind{"id": textField, "name": textField, "source": textField, "docker": boolField, "browser": boolField, "private": boolField, "teamId": textField, "repo": textField, "createdAt": timeField},
		sort:    []string{"name", "createdAt"},
	}
	proposalList = listSpec{
		filters: map[string]fieldKind{"sandboxId": textField, "blueprintId": textField, "createdAt": timeField},
		sort:    []string{"createdAt"},
	}
	runList = listSpec{
		filters: map[string]fieldKind{"kind": textField, "reason": textField, "state": textField, "createdAt": timeField},
		sort:    []string{"createdAt"},
	}
	findingList = listSpec{
		filters: map[string]fieldKind{"id": textField, "package": textField, "severity": textField, "group": textField, "blocking": boolField},
		key:     "key",
	}
	exceptionList = listSpec{
		filters: map[string]fieldKind{"scope": textField, "targetId": textField, "kind": textField, "vulnId": textField, "createdAt": timeField, "expiresAt": timeField},
		sort:    []string{"createdAt", "expiresAt"},
	}
	sandboxList = listSpec{
		filters: map[string]fieldKind{
			"id": textField, "title": textField, "ownerId": textField, "teamId": textField, "blueprint": textField, "repoUrl": textField,
			"state": textField, "connected": boolField, "createdAt": timeField, "updatedAt": timeField,
		},
		sort: []string{"title", "state", "createdAt", "updatedAt"},
	}
	themeList = listSpec{
		filters: map[string]fieldKind{"name": textField, "active": boolField, "createdAt": timeField},
		sort:    []string{"name", "createdAt"},
	}
	memoryList = listSpec{
		filters: map[string]fieldKind{"repo": textField, "teamId": textField, "title": textField, "byAgent": boolField, "createdAt": timeField, "updatedAt": timeField},
		sort:    []string{"title", "createdAt", "updatedAt"},
	}
	triggerList = listSpec{
		filters: map[string]fieldKind{"provider": textField, "ownerId": textField, "teamId": textField, "repoUrl": textField, "blueprint": textField, "createdAt": timeField},
		sort:    []string{"createdAt"},
	}
	reviewList = listSpec{
		filters: map[string]fieldKind{"state": textField, "updatedAt": timeField},
		sort:    []string{"updatedAt"},
	}
	boardList = listSpec{
		filters: map[string]fieldKind{"name": textField},
		sort:    []string{"name"},
	}
	scheduleList = listSpec{
		filters: map[string]fieldKind{"name": textField, "ownerId": textField, "teamId": textField, "repoUrl": textField, "blueprint": textField, "paused": boolField, "nextRunAt": timeField},
		sort:    []string{"name", "nextRunAt"},
	}
	connectionList = listSpec{
		filters: map[string]fieldKind{"name": textField, "provider": textField, "baseUrl": textField, "default": boolField, "createdAt": timeField},
		sort:    []string{"name", "createdAt"},
	}
	secretList = listSpec{
		filters: map[string]fieldKind{"name": textField},
		sort:    []string{"name"},
		key:     "name",
	}
	providerList = listSpec{
		filters: map[string]fieldKind{"name": textField, "kind": textField, "enabled": boolField},
		sort:    []string{"name"},
	}
	networkHostList = listSpec{
		filters: map[string]fieldKind{"host": textField, "allowed": boolField, "source": textField, "acceptsUploads": boolField, "createdAt": timeField},
		sort:    []string{"host", "createdAt"},
		key:     "host",
	}
	networkBlockList = listSpec{
		filters: map[string]fieldKind{"host": textField, "count": numberField, "lastAt": timeField},
		sort:    []string{"host", "count", "lastAt"},
		key:     "host",
	}
	networkRequestList = listSpec{
		filters: map[string]fieldKind{"host": textField, "blueprintId": textField, "teamId": textField, "internal": boolField, "status": textField, "mine": boolField, "createdAt": timeField, "expiresAt": timeField},
		sort:    []string{"createdAt", "expiresAt", "host"},
	}
	networkGrantList = listSpec{
		filters: map[string]fieldKind{"host": textField, "blueprintId": textField, "teamId": textField, "createdAt": timeField, "expiresAt": timeField},
		sort:    []string{"host", "createdAt", "expiresAt"},
		key:     "host",
	}
	teamList = listSpec{
		filters: map[string]fieldKind{"name": textField, "members": numberField, "createdAt": timeField},
		sort:    []string{"name", "createdAt"},
	}
	memberList = listSpec{
		filters: map[string]fieldKind{"name": textField, "email": textField, "role": textField},
		sort:    []string{"name", "email"},
		key:     "userId",
	}
	sharedList = listSpec{
		filters: map[string]fieldKind{"ownerName": textField, "sandboxTitle": textField, "expiresAt": timeField},
		sort:    []string{"expiresAt"},
	}
	handoffList = listSpec{
		filters: map[string]fieldKind{"ownerName": textField, "title": textField, "createdAt": timeField, "expiresAt": timeField},
		sort:    []string{"createdAt", "expiresAt"},
	}
	splitList = listSpec{
		filters: map[string]fieldKind{"title": textField, "state": textField, "createdAt": timeField, "updatedAt": timeField},
		sort:    []string{"createdAt", "updatedAt"},
	}
	printList = listSpec{
		filters: map[string]fieldKind{"session": textField, "createdAt": timeField},
		sort:    []string{"createdAt"},
	}
	recordingList = listSpec{
		filters: map[string]fieldKind{"sandboxId": textField, "session": textField, "recording": boolField, "startedAt": timeField, "expiresAt": timeField, "bytes": numberField},
		sort:    []string{"startedAt", "expiresAt", "bytes"},
	}
	storedRecordingList = listSpec{
		filters: map[string]fieldKind{"ownerName": textField, "ownerEmail": textField, "recording": boolField, "startedAt": timeField, "expiresAt": timeField, "bytes": numberField},
		sort:    []string{"startedAt", "expiresAt", "bytes", "ownerName"},
	}
	tokenList = listSpec{
		filters: map[string]fieldKind{
			"name": textField, "ownerId": textField, "owner": textField, "ownerEmail": textField, "expired": boolField,
			"createdAt": timeField, "expiresAt": timeField, "lastUsedAt": timeField,
		},
		sort: []string{"name", "owner", "createdAt", "expiresAt", "lastUsedAt"},
	}
	personList = listSpec{
		filters: map[string]fieldKind{
			"name": textField, "email": textField, "role": textField, "origin": textField, "disabled": boolField, "createdAt": timeField,
		},
		sort: []string{"name", "email", "createdAt"},
	}

	placeList = listSpec{
		filters: map[string]fieldKind{"device": textField, "createdAt": timeField, "lastSeenAt": timeField},
		sort:    []string{"lastSeenAt", "createdAt"},
	}

	webhookList = listSpec{
		filters: map[string]fieldKind{
			"name": textField, "scope": textField, "ownerId": textField, "teamId": textField, "host": textField, "state": textField, "createdAt": timeField,
		},
		sort: []string{"createdAt", "name"},
	}

	queueList = listSpec{
		filters: map[string]fieldKind{
			"kind": textField, "reason": textField, "triggerId": textField, "teamId": textField, "ownerId": textField, "since": timeField,
		},
		sort: []string{"since"},
	}

	// As três abaixo crescem sem limite e são paginadas no banco: um filtro novo
	// aqui precisa da coluna correspondente em pgstore.
	taskList = listSpec{
		filters: map[string]fieldKind{
			"state": textField, "sandboxId": textField, "triggerId": textField, "project": textField, "title": textField, "createdAt": timeField,
		},
		sort: []string{"createdAt"},
	}
	auditList = listSpec{
		filters: map[string]fieldKind{"actorId": textField, "actor": textField, "action": textField, "target": textField, "tokenId": textField, "at": timeField},
		sort:    []string{"at"},
	}
	deliveryList = listSpec{
		filters: map[string]fieldKind{"status": textField, "type": textField, "eventId": textField, "createdAt": timeField},
		sort:    []string{"createdAt"},
	}
)
