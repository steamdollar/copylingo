package main

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/lsj/copylingo/internal/model"
)

const japanese = "ja"

// data/<language>/<level>.json is the source of truth; these checks catch a bad file at test time, not seed time.

// TestRecordIntegrity checks every level file. Keys are the upsert identity, so they must be unique across
// levels. Only listening questions may sit outside a material.
func TestRecordIntegrity(t *testing.T) {
	t.Parallel()

	materials, looseQuestions, err := loadRecords(japanese)
	if err != nil {
		t.Fatalf(
			"loadRecords: %v",
			err,
		)
	}
	if len(materials) == 0 {
		t.Fatal("no material records loaded")
	}
	materialKeys := make(map[string]bool)
	questionKeys := make(map[string]bool)
	checkQuestionKey := func(question model.Question) {
		if questionKeys[*question.QuestionKey] {
			t.Fatalf(
				"duplicate question key %q",
				*question.QuestionKey,
			)
		}
		questionKeys[*question.QuestionKey] = true
	}
	for _, material := range materials {
		// Language and level are stamped from the file path; ID,
		// content_id, and created_at belong to the database.
		if !strings.HasPrefix(
			material.MaterialKey,
			japanese+":",
		) || material.Category == "" || material.Title == "" || !validDifficulty(material.Difficulty) ||
			material.Language != japanese ||
			material.ProficiencyLevel == "" ||
			material.ID != 0 ||
			material.ContentID != nil ||
			!material.CreatedAt.IsZero() {
			t.Fatalf(
				"invalid material record %q",
				material.MaterialKey,
			)
		}
		assertMaterialPayload(
			t,
			*material,
		)
		if materialKeys[material.MaterialKey] {
			t.Fatalf(
				"duplicate material key %q",
				material.MaterialKey,
			)
		}
		materialKeys[material.MaterialKey] = true
		for _, question := range material.Questions {
			assertQuestionRecord(
				t,
				question,
			)
			checkQuestionKey(question)
		}
	}
	for _, question := range looseQuestions {
		assertQuestionRecord(
			t,
			*question,
		)
		if question.Category != model.CategoryListening {
			t.Fatalf(
				"material-less question %q must be listening, got %q",
				*question.QuestionKey,
				question.Category,
			)
		}
		checkQuestionKey(*question)
	}
}

// validDifficulty mirrors the materials/questions CHECK constraint in
// migrations/001_init.sql, so a bad value fails here instead of mid-seed.
func validDifficulty(difficulty int) bool {
	return difficulty >= 1 && difficulty <= 10
}

// requiredPayloadKeys lists, per category, the payload keys the bot's study
// cards read. Each must hold a non-empty string or a non-empty array. A new
// category must add its row here.
var requiredPayloadKeys = map[model.MaterialCategory][]string{
	model.MaterialCategoryKana:       {"kana", "romaji", "script"},
	model.MaterialCategoryVocabulary: {"kana", "kanji", "meaning_ko", "part_of_speech"},
	model.MaterialCategoryGrammar: {
		"pattern",
		"meaning_ko",
		"explanation_ko",
		"example",
		"example_reading",
		"translation_ko",
	},
	model.MaterialCategoryReading: {"passage", "reading", "key_vocabulary"},
}

func assertMaterialPayload(
	t *testing.T,
	material materialRecord,
) {
	t.Helper()
	keys, ok := requiredPayloadKeys[material.Category]
	if !ok {
		t.Fatalf(
			"material %q: no payload rules for category %q",
			material.MaterialKey,
			material.Category,
		)
	}
	var payload map[string]any
	if err := json.Unmarshal(
		material.Payload,
		&payload,
	); err != nil {
		t.Fatalf(
			"material %q payload: %v",
			material.MaterialKey,
			err,
		)
	}
	for _, key := range keys {
		var present bool
		switch value := payload[key].(type) {
		case string:
			present = value != ""
		case []any:
			present = len(value) > 0
		}
		if !present {
			t.Fatalf(
				"material %q payload has no %q: %s",
				material.MaterialKey,
				key,
				material.Payload,
			)
		}
	}
}

// TestKanjiNotes checks the optional vocabulary "kanji_notes": the key is omitted rather than null or empty,
// notes decode strictly, and a kanji's note is identical in every word that uses it.
func TestKanjiNotes(t *testing.T) {
	t.Parallel()

	materials, _, err := loadRecords(japanese)
	if err != nil {
		t.Fatalf(
			"loadRecords: %v",
			err,
		)
	}
	noteByCharacter := make(map[string]string)
	keyByCharacter := make(map[string]string)
	for _, material := range materials {
		if material.Category != model.MaterialCategoryVocabulary {
			continue
		}
		var payload struct {
			Kanji      string           `json:"kanji"`
			KanjiNotes *json.RawMessage `json:"kanji_notes"`
		}
		if err := json.Unmarshal(
			material.Payload,
			&payload,
		); err != nil {
			t.Fatalf(
				"material %q payload: %v",
				material.MaterialKey,
				err,
			)
		}
		if payload.KanjiNotes == nil {
			continue
		}
		var notes []model.KanjiNote
		decoder := json.NewDecoder(bytes.NewReader(*payload.KanjiNotes))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&notes); err != nil || len(notes) == 0 {
			t.Fatalf(
				"material %q kanji_notes must be a non-empty note list: %v",
				material.MaterialKey,
				err,
			)
		}
		seen := make(map[string]bool)
		for _, note := range notes {
			if utf8.RuneCountInString(note.Character) != 1 || !strings.Contains(
				payload.Kanji,
				note.Character,
			) || seen[note.Character] {
				t.Fatalf(
					"material %q: note char %q must be one kanji of %q, once",
					material.MaterialKey,
					note.Character,
					payload.Kanji,
				)
			}
			seen[note.Character] = true
			if problem := kanjiNoteProblem(note); problem != "" {
				t.Fatalf(
					"material %q kanji %q: %s",
					material.MaterialKey,
					note.Character,
					problem,
				)
			}
			encoded, _ := json.Marshal(note)
			if previous, ok := noteByCharacter[note.Character]; ok && previous != string(encoded) {
				t.Fatalf(
					"kanji %q has different notes in %q and %q",
					note.Character,
					keyByCharacter[note.Character],
					material.MaterialKey,
				)
			}
			noteByCharacter[note.Character] = string(encoded)
			keyByCharacter[note.Character] = material.MaterialKey
		}
	}
}

func kanjiNoteProblem(note model.KanjiNote) string {
	// A note may leave explanation_ko empty when its parts line says all there is.
	if !note.Type.Valid() || len(note.Parts) == 0 && strings.TrimSpace(note.ExplanationKo) == "" {
		return "needs a valid type, and explanation_ko when it has no parts"
	}
	// A meaning_sound part is the note's sound part that also glosses its meaning (ADR-088).
	var sound *model.KanjiPart
	hasForm := false
	for i, part := range note.Parts {
		if utf8.RuneCountInString(part.Part) != 1 || !part.Role.Valid() {
			return "each part needs one character and a valid role"
		}
		switch part.Role {
		case model.KanjiPartSound, model.KanjiPartMeaningSound:
			if sound != nil || part.Base != "" {
				return "at most one sound or meaning_sound part, without base"
			}
			if (part.Role == model.KanjiPartMeaningSound) != (part.GlossKo != "") {
				return "a meaning_sound part needs gloss_ko, a sound part has none"
			}
			sound = &note.Parts[i]
		default:
			if part.GlossKo == "" || part.On != "" || part.HunEum != "" {
				return "meaning and form parts need gloss_ko and no on or hun_eum"
			}
			if problem := radicalBaseProblem(part); problem != "" {
				return problem
			}
			hasForm = hasForm || part.Role == model.KanjiPartForm
		}
	}
	if note.Type == model.KanjiNotePhonoSemantic {
		// A sound part outside the phone-safe ranges is left out of parts, so the explanation has to say where it is.
		if sound == nil && !hasForm && strings.TrimSpace(note.ExplanationKo) == "" {
			return "phono_semantic needs a sound or form part, or an explanation of the sound part it cannot show"
		}
	} else if sound != nil {
		return "only phono_semantic may have a sound or meaning_sound part"
	}
	return ""
}

func TestKanjiNoteProblemSoundRoles(t *testing.T) {
	t.Parallel()

	woman := model.KanjiPart{Part: "女", Role: model.KanjiPartMeaning, GlossKo: "여자"}
	sound := model.KanjiPart{Part: "昏", Role: model.KanjiPartSound, HunEum: "어두울 혼", On: "コン"}
	meaningSound := model.KanjiPart{
		Part:    "昏",
		Role:    model.KanjiPartMeaningSound,
		GlossKo: "저물녘",
		HunEum:  "어두울 혼",
		On:      "コン",
	}
	soundWithGloss := sound
	soundWithGloss.GlossKo = "저물녘"
	meaningSoundWithoutGloss := meaningSound
	meaningSoundWithoutGloss.GlossKo = ""
	for _, testCase := range []struct {
		name      string
		noteType  model.KanjiNoteType
		parts     []model.KanjiPart
		wantValid bool
	}{
		{"sound part", model.KanjiNotePhonoSemantic, []model.KanjiPart{woman, sound}, true},
		{"meaning_sound part", model.KanjiNotePhonoSemantic, []model.KanjiPart{woman, meaningSound}, true},
		{"meaning_sound without gloss", model.KanjiNotePhonoSemantic, []model.KanjiPart{woman, meaningSoundWithoutGloss}, false},
		{"sound with gloss", model.KanjiNotePhonoSemantic, []model.KanjiPart{woman, soundWithGloss}, false},
		{"sound and meaning_sound together", model.KanjiNotePhonoSemantic, []model.KanjiPart{sound, meaningSound}, false},
		{"meaning_sound outside phono_semantic", model.KanjiNoteCompound, []model.KanjiPart{woman, meaningSound}, false},
	} {
		t.Run(
			testCase.name,
			func(t *testing.T) {
				problem := kanjiNoteProblem(model.KanjiNote{
					Character: "婚",
					Type:      testCase.noteType,
					Parts:     testCase.parts,
				})
				if (problem == "") != testCase.wantValid {
					t.Errorf(
						"kanjiNoteProblem = %q, want valid %v",
						problem,
						testCase.wantValid,
					)
				}
			},
		)
	}
}

// radicalBases lists the kanji each radical variant may stand for as a part's base. A meaning part always
// names it, except 月 and 王, which also write the moon and the king.
var radicalBases = map[string][]string{
	"扌": {"手"},
	"氵": {"水"},
	"忄": {"心"},
	"亻": {"人"},
	"刂": {"刀"},
	"阝": {"阜", "邑"},
	"礻": {"示"},
	"衤": {"衣"},
	"灬": {"火"},
	"犭": {"犬"},
	"冫": {"氷"},
	"飠": {"食"},
	"釒": {"金"},
	"糹": {"糸"},
	"爫": {"爪"},
	"耂": {"老"},
	"月": {"肉"},
	"王": {"玉"},
}

func radicalBaseProblem(part model.KanjiPart) string {
	bases, isVariant := radicalBases[part.Part]
	switch {
	case !isVariant && part.Base != "":
		return "only a radical variant may have a base"
	case !isVariant:
		return ""
	// A form part only looks like the variant, as 扌 in 折 is cut grass.
	case part.Base == "" && part.Role == model.KanjiPartMeaning && part.Part != "月" && part.Part != "王":
		return "radical variant " + part.Part + " needs its base"
	case part.Base != "" && !slices.Contains(
		bases,
		part.Base,
	):
		return "radical variant " + part.Part + " has base " + part.Base + ", want one of " + strings.Join(
			bases,
			"/",
		)
	}
	return ""
}

// TestKanjiReadings checks the optional vocabulary "kanji_readings": entries decode strictly and follow the
// word's kanji in order, and each kanji lists the same on'yomi and 훈음 in every word.
func TestKanjiReadings(t *testing.T) {
	t.Parallel()

	materials, _, err := loadRecords(japanese)
	if err != nil {
		t.Fatalf(
			"loadRecords: %v",
			err,
		)
	}
	kanjiLevelByCharacter := make(map[string]string)
	keyByCharacter := make(map[string]string)
	for _, material := range materials {
		if material.Category != model.MaterialCategoryVocabulary {
			continue
		}
		var payload struct {
			Kanji         string           `json:"kanji"`
			KanjiReadings *json.RawMessage `json:"kanji_readings"`
		}
		if err := json.Unmarshal(
			material.Payload,
			&payload,
		); err != nil {
			t.Fatalf(
				"material %q payload: %v",
				material.MaterialKey,
				err,
			)
		}
		if payload.KanjiReadings == nil {
			continue
		}
		var readings []model.KanjiReading
		decoder := json.NewDecoder(bytes.NewReader(*payload.KanjiReadings))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&readings); err != nil || len(readings) == 0 {
			t.Fatalf(
				"material %q kanji_readings must be a non-empty list: %v",
				material.MaterialKey,
				err,
			)
		}
		rest := payload.Kanji
		for _, reading := range readings {
			at := strings.Index(
				rest,
				reading.Text,
			)
			if at < 0 {
				t.Fatalf(
					"material %q: reading text %q is not next in %q",
					material.MaterialKey,
					reading.Text,
					payload.Kanji,
				)
			}
			rest = rest[at+len(reading.Text):]
			if problem := kanjiReadingProblem(reading); problem != "" {
				t.Fatalf(
					"material %q reading %q: %s",
					material.MaterialKey,
					reading.Text,
					problem,
				)
			}
			if reading.Type == model.KanjiReadingJukuji {
				continue
			}
			kanjiLevel := strings.Join(
				reading.On,
				"·",
			) + " / " + reading.HunEum
			if previous, ok := kanjiLevelByCharacter[reading.Text]; ok && previous != kanjiLevel {
				t.Fatalf(
					"kanji %q lists on'yomi / 훈음 %q in %q but %q in %q",
					reading.Text,
					previous,
					keyByCharacter[reading.Text],
					kanjiLevel,
					material.MaterialKey,
				)
			}
			kanjiLevelByCharacter[reading.Text] = kanjiLevel
			keyByCharacter[reading.Text] = material.MaterialKey
		}
	}
}

func kanjiReadingProblem(reading model.KanjiReading) string {
	if !reading.Type.Valid() || reading.Reading == "" || strings.TrimFunc(
		reading.Reading,
		isHiragana,
	) != "" {
		return "needs a valid type and a hiragana reading"
	}
	if strings.TrimSpace(reading.HunEum) == "" {
		return "needs a 훈음"
	}
	for _, on := range reading.On {
		if on == "" || strings.TrimFunc(
			on,
			isKatakana,
		) != "" {
			return "each on'yomi must be katakana"
		}
	}
	single := utf8.RuneCountInString(reading.Text) == 1
	switch reading.Type {
	case model.KanjiReadingJukuji:
		if single || len(reading.On) > 0 {
			return "a jukuji group spans several characters and has no on'yomi"
		}
	case model.KanjiReadingOn:
		if !single || len(reading.On) == 0 {
			return "an on reading is one kanji that lists its on'yomi"
		}
	default:
		if !single {
			return "a kun reading is one kanji"
		}
	}
	return ""
}

func isHiragana(character rune) bool {
	return character >= 'ぁ' && character <= 'ゖ'
}

func isKatakana(character rune) bool {
	return character >= 'ァ' && character <= 'ヶ'
}

func assertQuestionRecord(
	t *testing.T,
	question model.Question,
) {
	t.Helper()
	// Language and level are stamped from the file path; the remaining
	// pointer fields and ID belong to the database or the seeder.
	if question.QuestionKey == nil || !strings.HasPrefix(
		*question.QuestionKey,
		japanese+":",
	) || question.Skill == nil || *question.Skill == "" || question.Type == "" || question.Category == "" ||
		question.Prompt == "" ||
		question.CorrectAnswer == "" ||
		!validDifficulty(question.Difficulty) ||
		question.Language != japanese ||
		question.ProficiencyLevel == "" ||
		question.ID != 0 ||
		question.ContentID != nil ||
		question.MaterialID != nil ||
		question.AudioPath != nil ||
		question.AudioFileID != nil ||
		!question.CreatedAt.IsZero() {
		t.Fatalf(
			"invalid question record: %+v",
			question,
		)
	}
	var options []string
	if err := json.Unmarshal(
		question.Options,
		&options,
	); err != nil {
		t.Fatalf(
			"question %q options: %v",
			*question.QuestionKey,
			err,
		)
	}
	switch question.Type {
	case model.QuestionMultipleChoice, model.QuestionReadingComprehension, model.QuestionListening:
		distinct := make(map[string]bool)
		for _, option := range options {
			distinct[option] = true
		}
		if len(options) != 4 || len(distinct) != 4 || !distinct[question.CorrectAnswer] {
			t.Fatalf(
				"question %q needs 4 distinct options including answer %q, got %v",
				*question.QuestionKey,
				question.CorrectAnswer,
				options,
			)
		}
	case model.QuestionWordOrder:
		if len(options) < 2 || strings.Join(
			options,
			"",
		) != question.CorrectAnswer {
			t.Fatalf(
				"word-order question %q chunks do not join to the answer",
				*question.QuestionKey,
			)
		}
	}
	if question.Category == model.CategoryListening &&
		(question.AudioScript == nil || *question.AudioScript == "") {
		t.Fatalf(
			"listening question %q has no audio script",
			*question.QuestionKey,
		)
	}
}

func questionKey(key string) *string {
	return &key
}

func TestCollectQuestionsLinksNestedQuestions(t *testing.T) {
	t.Parallel()

	vocabulary := model.Question{
		QuestionKey:   questionKey("ja:question:n4:sample_vocab"),
		Skill:         model.SkillPointer(model.SkillVocabularyKanjiReading),
		Type:          model.QuestionFillBlank,
		Category:      model.CategoryVocabulary,
		Prompt:        "「経験」의 읽기를 쓰세요.",
		Options:       []byte(`[]`),
		CorrectAnswer: "けいけん",
		Difficulty:    2,
	}
	listening := model.Question{
		QuestionKey:   questionKey("ja:listening:n4:sample_listening"),
		Skill:         model.SkillPointer(model.SkillListeningTask),
		Type:          model.QuestionListening,
		Category:      model.CategoryListening,
		Prompt:        "몇 시에 갑니까?",
		CorrectAnswer: "9시",
		Difficulty:    1,
	}
	materials := []*materialRecord{
		{
			Material:  model.Material{ID: 42, MaterialKey: "ja:vocab:n4_word_0001"},
			Questions: []model.Question{vocabulary},
		},
		{Material: model.Material{ID: 43, MaterialKey: "ja:vocab:n4_word_0002"}},
	}
	questions := collectQuestions(
		materials,
		[]*model.Question{&listening},
	)
	if len(questions) != 2 {
		t.Fatalf(
			"question count = %d, want 2",
			len(questions),
		)
	}
	if nested := questions[0]; *nested.QuestionKey != *vocabulary.QuestionKey || nested.MaterialID == nil ||
		*nested.MaterialID != 42 {
		t.Fatalf(
			"nested question not linked to its material: %+v",
			nested,
		)
	}
	if standalone := questions[1]; *standalone.QuestionKey != *listening.QuestionKey ||
		standalone.MaterialID != nil {
		t.Fatalf(
			"material-less question linked to a material: %+v",
			standalone,
		)
	}
}

func TestParseLanguageArgument(t *testing.T) {
	t.Parallel()

	languages := []string{japanese}
	language, err := parseLanguageArgument(
		[]string{japanese},
		languages,
	)
	if err != nil || language != japanese {
		t.Fatalf(
			"parseLanguageArgument(%q) = %q, %v; want %q, nil",
			japanese,
			language,
			err,
			japanese,
		)
	}
	// Missing, extra, unknown and non-exact arguments all fail before any
	// loading.
	for _, arguments := range [][]string{
		nil,
		{japanese, "n5"},
		{""},
		{"el"},
		{"JA"},
		{" ja"},
	} {
		if _, err := parseLanguageArgument(
			arguments,
			languages,
		); err == nil {
			t.Fatalf(
				"parseLanguageArgument(%q) error = nil, want error",
				arguments,
			)
		}
	}
}

// inlineFurigana matches a kanji immediately followed by a parenthesized kana reading, e.g. 会社(かいしゃ).
var inlineFurigana = regexp.MustCompile(
	`[\x{4E00}-\x{9FFF}\x{3400}-\x{4DBF}々〆ヶ][(（][\x{3041}-\x{3096}\x{30A1}-\x{30FA}ー]+[)）]`,
)

// TestSentenceExplanationsHaveNoInlineFurigana keeps phone-unfriendly furigana out of sentence-level
// explanations. Word-level skills are exempt because the reading is the tested content there.
func TestSentenceExplanationsHaveNoInlineFurigana(t *testing.T) {
	t.Parallel()

	materials, looseQuestions, err := loadRecords(japanese)
	if err != nil {
		t.Fatalf(
			"loadRecords: %v",
			err,
		)
	}
	sentenceSkills := []model.Skill{
		model.SkillGrammarForm,
		model.SkillGrammarText,
		model.SkillSentenceComposition,
		model.SkillListeningKeyPoint,
		model.SkillListeningOutline,
		model.SkillListeningQuickResponse,
		model.SkillListeningTask,
		model.SkillListeningVerbal,
		model.SkillReadingInformation,
		model.SkillReadingMedium,
		model.SkillReadingShort,
		model.SkillVocabularyContext,
		model.SkillVocabularyParaphrase,
		model.SkillVocabularyUsage,
	}
	check := func(question model.Question) {
		if question.Skill == nil || !slices.Contains(
			sentenceSkills,
			*question.Skill,
		) {
			return
		}
		if found := inlineFurigana.FindString(question.Explanation); found != "" {
			t.Errorf(
				"question %q (%s) explanation has inline furigana %q",
				*question.QuestionKey,
				*question.Skill,
				found,
			)
		}
	}
	for _, material := range materials {
		for _, question := range material.Questions {
			check(question)
		}
	}
	for _, question := range looseQuestions {
		check(*question)
	}
}
