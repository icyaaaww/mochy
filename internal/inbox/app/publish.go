package app

import "github.com/mochyai/mochy/internal/inbox/domain"

func queuedFact(e domain.ItemQueued) ItemQueuedV1 {
	return ItemQueuedV1{Item: e.Item, Owner: e.Owner, Branch: e.Branch, Kind: e.Kind, Mode: e.Mode, Seq: e.Seq}
}

func askedFact(e domain.QuestionAsked) QuestionAskedV1 {
	return QuestionAskedV1{Question: e.Question, Owner: e.Owner, Branch: e.Branch, RootBranch: e.RootBranch,
		Run: e.Run, RootRun: e.RootRun, Kind: e.Kind, Subject: e.Subject, Deadline: e.Deadline}
}
