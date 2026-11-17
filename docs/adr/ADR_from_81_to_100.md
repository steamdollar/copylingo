# CopyLingo 의사결정 기록 (ADR)

## ADR-081: 학습 로직에 언어별 분기를 두지 않는다

- 날짜: 2026-10-26
- 상태: 승인됨
- 배경:
  - 레벨 순서·인접 레벨·레벨 통계 정렬이 일본어 전용으로 짜여 있었다. service에 `japaneseProficiencyLevels`·`jlptLevelRank`와 `if language != "ja"`·`if user.Language == "ja"` 분기가 있었다. 일본어가 아닌 언어는 오류 없이 다른 경로(그 레벨만 범위, 정렬 없음)를 탔다.
  - 2026-10-26 수정(ADR-079 정정)에서 레벨 순서를 언어 key map `proficiencyLevels`로 옮기고, `levelRank`·`neighborLevels`·`sessionLevelsFor`가 이 map만 읽게 바꿨다. 이 방식을 이후 모든 작업의 규칙으로 고정한다.
- 결정:
  - 로직 코드(service·bot·scheduler·repository·miniapp)는 학습 언어나 레벨 이름으로 분기하지 않는다. 언어별 사실은 언어를 key로 하는 data에 두고, 로직은 언어를 인자로 받아 조회한다.
  - data에 없는 언어·레벨은 오류나 예외 분기가 아니라 중립 기본값으로 처리한다(그 레벨만 범위, 순위 맨 뒤).
  - 일부 언어에만 있는 기능(가나 손글씨, 한자 해설)은 언어 코드가 아니라 문제 유형이나 data 유무로 켠다.
  - 원칙은 AGENTS.md §4 원칙 4에, 구현 규칙은 CONVENTIONS.md "Learning-language neutrality"에 둔다.
- 버린 대안:
  - 언어가 늘 때마다 분기 추가: 언어마다 로직 경로가 갈라져 테스트·검토 범위가 언어 수만큼 늘어난다.
  - 언어별 strategy interface 구현체: 지금 언어 간 차이는 data(레벨 순서·콘텐츠)뿐이라 과하다. 편성 규칙 자체가 언어마다 달라질 때 다시 검토한다.
- 결과:
  - 언어 추가는 data 추가(레벨 순서 배열, seed 파일)로 끝나고, 같은 편성 규칙이 그대로 적용된다.
  - 레벨·언어 로직 테스트는 data에 없는 언어·레벨 사례를 포함한다(`TestNeighborLevels`의 `en`/`B1`, `ja`/`N0`).
  - 단일 언어 외부 출처 adapter(`internal/pipeline/fetcher_nhk.go`)의 상수와 CLI 기본값(`cmd/admin/generate_listening_audio`의 `-language ja`)은 로직 분기가 아니므로 허용한다.

## ADR-082: 청해 음성 생성(TTS)은 서버 밖 admin 도구에서만 한다

- 날짜: 2026-10-26
- 상태: 승인됨 (ADR-079의 "scheduler가 Study·Quiz 범위 레벨 음성을 채운다"와 ADR-031의 "하루 몇 개씩 잔고 채움"을 대체)
- 배경:
  - 서버 scheduler가 30분 tick마다 사용자 레벨별로 `AudioService.TopUpSessionAudio`를 불러 TTS(LLM vendor 호출)를 돌렸다. 사용자 요청과 무관한 배치 작업이 서버 프로세스 안에 있었다.
  - 같은 일을 하는 `cmd/admin/generate_listening_audio`가 이미 있었고, 청해 150문항 전부 음성이 있었다. 청해 문항은 seed로만 늘어나므로 생성 시점도 seed 직후로 정해진다.
  - 서버가 TTS client를 들고 있어서 음성 전송(MinIO 읽기)까지 LLM API key 유무에 묶였다(key 없으면 `audio`가 nil).
- 결정:
  - 서버에서 음성 생성을 지운다. scheduler의 `topUpAudio`·`Deps.Audio`, `AudioService.TopUpSessionAudio`를 삭제한다.
  - `AudioService`를 둘로 나눈다. 서버용 `AudioService`는 저장된 클립 읽기(`GetClip`)와 Telegram file_id 저장(`CacheFileID`)만 한다. 생성은 `AudioGenerator.TopUpAudio`가 맡고 admin 도구만 쓴다.
  - admin 도구는 `-level` 없이 한 언어의 모든 레벨에서 음성 없는 청해를 채운다(`GetListeningNeedingAudio(language, limit)`).
  - `bootstrap`에는 둘이 같이 쓰는 S3 store 조립(`NewAudioStore`)만 남긴다. TTS client 조립은 admin 도구 안으로 옮긴다.
- 버린 대안:
  - scheduler top-up 유지: seed를 잊어도 언젠가 채워지는 안전망이지만, 서버가 배치 TTS와 vendor rate-limit·key를 계속 떠안는다.
  - seeder가 seed 직후 TTS까지 호출: 명령 하나로 끝나지만 seed가 vendor 장애·rate-limit에 묶인다. seed는 DB만 다루게 둔다.
  - 서버 `AudioService`에 TTS client를 nil로 넘기기: 분리 없이 끝나지만 nil 분기가 늘어난다.
- 결과:
  - 새 청해 문항을 seed한 뒤 `go run ./cmd/admin/generate_listening_audio -language ja`를 실행해야 한다. 잊으면 그 문항은 오류 없이 출제에서 빠진다(README 설치 절차에 명시).
  - 서버의 음성 전송은 LLM API key와 무관하게 항상 조립된다. 서버가 쓰는 LLM은 채점과 학습 질문 답변뿐이다.

## ADR-083: LLM API key를 필수로 하고, subjective 문항 타입을 삭제한다

- 날짜: 2026-10-27
- 상태: 승인됨
- 배경:
  - key가 없으면 config는 WARN만 남기고 서버를 띄웠다. LLM client의 guard는 `client == nil || model == ""`를 봤는데, 둘 다 운영에서 비지 않아 guard가 동작하지 않았다. 그래서 key가 없으면 빈 key로 vendor를 호출해 인증 실패가 일반 에러로 나갔고, `ErrAIConfigMissing` → `ErrAIUnavailable` 경로(오답 처리 후 진행, Mini App 503 "설정 사용 불가")는 쓰이지 않았다.
  - key 없이 서버를 돌리는 곳이 없다(CI 없음, 서버를 띄우는 테스트 없음, compose는 env를 그대로 넘김). Telegram token은 이미 필수다.
  - subjective(LLM 의미 채점) 문항은 seed에도 DB에도 0건이었다. 서버의 LLM 사용처는 손글씨 채점과 학습 질문 답변뿐이다(TTS는 ADR-082로 서버 밖).
- 결정:
  - `llm.api_key`가 비면 config 검증이 실패해 서버(와 config를 읽는 모든 cmd)가 시작하지 않는다.
  - `ErrAIConfigMissing`·`ErrAIUnavailable`·LLM client guard 3곳·Mini App 503 매핑을 지운다.
  - subjective 타입을 지운다: `model.QuestionSubjective`, `GradeAnswer`(LLM), grader 분기, 오답 처리 fallback(`GradingUnavailable`), 입력 중 표시 hook(`OnAIGrading`), AI 피드백 문구. 텍스트·선택지 답은 모두 exact-match다.
  - key가 있지만 무효(만료·폐기·한도 초과)한 경우는 런타임 에러로 처리한다. 손글씨는 기록 없이 에러를 돌려 재제출할 수 있다.
- 버린 대안:
  - `llm.enabled` 스위치(true면 key 필수, false면 LLM 기능 끔): key 없이 돌릴 실제 수요가 없다. 필요해지면 기본값 true로 추가하면 기존 설정이 깨지지 않는다.
  - guard가 key를 보도록 3줄 수정: key 없이 도는 상태를 계속 지원해야 하고, 그 상태에서 손글씨 문항이 막히는 문제가 남는다.
  - 시작 시 vendor를 호출해 key 검증: vendor 장애 때 서버 재시작까지 막힌다.
- 결과:
  - seeder·admin 도구도 config를 읽으므로 key가 필요하다(Telegram token과 같은 조건).
  - subjective 문항을 다시 넣으려면 LLM 채점 경로와 실패 정책을 새로 정해야 한다.

## ADR-084: 조립부가 채우는 의존에는 nil 방어 분기를 두지 않는다

- 날짜: 2026-10-27
- 상태: 승인됨 (ADR-059 §8.7 "nil 방어" 행의 "store nil 분기는 유지"를 대체)
- 배경:
  - ADR-059 §8.7은 service 의존의 nil 분기만 지우고 store nil 분기는 남겼다. 남긴 이유는 적혀 있지 않았고, 같은 ADR의 테스트 조립 원칙("빠진 의존은 nil로 남아 호출 시 바로 실패")과 어긋났다.
  - 운영 조립(`cmd/server`)은 모든 store·repo·limiter·claims·Mini App 화면 갱신자를 항상 채운다. nil 분기 약 37곳(service `Err{Quiz,Study}ActiveSessionDependencyMissing` 12곳, bot store 15곳, scheduler 7곳, Mini App 1곳, 청해 음성 1곳)은 일부만 채운 테스트에서만 실행됐다.
  - 몇몇 테스트는 nil repo를 "DB에 세션 없음" 대신 썼다. 분기가 조립 누락을 조용히 삼켜 버리므로, 실제 누락이 생기면 기능이 꺼진 채 로그만 남는다.
- 결정:
  - 생성자·조립부가 채우는 의존에는 nil 검사를 두지 않는다. 빠지면 첫 호출에서 nil panic으로 바로 드러난다.
  - 위 37곳과 sentinel 2개를 지운다. scheduler `claims`도 운영에서 항상 채워지므로 같은 기준으로 지운다.
  - 테스트는 필요한 의존을 fake로 채운다. "DB에 세션 없음"은 `sql.ErrNoRows`를 돌려주는 fake repo로 표현한다(bot 테스트 helper는 Quiz repo 기본값으로 둔다).
- 버린 대안:
  - store nil 분기 유지: 운영에서 실행되지 않는 경로를 테스트가 계속 고정하고, 조립 누락을 숨긴다.
  - 생성자에서 nil 검사 후 panic: 조립 누락을 시작 시점에 잡지만 생성자마다 검사 코드가 늘어난다. 조립부는 한 곳이고 첫 호출 panic으로 충분하다.
- 결과:
  - 데이터 조건 검사(예: 청해 문항의 `AudioPath` 없음)는 의존 nil 검사가 아니므로 남긴다.
  - 선택 의존이 다시 생기면 nil 대신 no-op 구현을 넣는다.

## ADR-085: graceful shutdown은 진행 중인 작업을 기다리고, 종료 순서 테스트용 interface를 지운다

- 날짜: 2026-11-09
- 상태: 승인됨 (ADR-059 §8.8 `app` 행의 종료 동작을 보강)
- 배경:
  - `app.shutdown`은 HTTP 요청만 기다렸다. `bot.Stop`은 polling만 멈추고 `go handleUpdate`로 띄운 handler를 기다리지 않았다. `scheduler.Stop`은 `cron.Stop()`이 돌려주는 완료 ctx를 버리고 바로 rate limiter를 껐다.
  - 그 직후 `Close`가 DB·Redis를 닫는다. 처리 중인 handler는 연결이 닫힌 채 실패한다. 발송 job은 Redis에 당일 push claim을 먼저 잡고 세션을 만들어 보낸다. 그 사이에 재시작하면 claim만 남아 그날 그 slot의 세션이 다시 발송되지 않는다. limiter를 먼저 끄면 job이 ticker를 기다리며 그 자리에서 멈춘다.
  - `cmd/server/app_test.go`는 fake로 Start/Stop 호출 순서와 "포트 충돌 시 아무것도 시작하지 않음"만 고정했다. 진행 중 작업을 기다리는지는 보지 않았다. 이 fake를 끼우려고 `updatePoller`·`jobScheduler`·`miniAppRefresher` interface 3개를 두었다. 운영 구현은 각각 하나였다.
- 결정:
  - `bot.Stop(ctx)`: polling을 멈추고 loop가 끝난 뒤 진행 중 handler(`sync.WaitGroup`)가 모두 끝날 때까지 기다린다. update channel이 닫히면 빈 update를 처리하지 않고 loop를 끝낸다.
  - `scheduler.Stop(ctx)`: 새 tick을 막고 실행 중 job이 끝날 때까지 기다린 뒤 rate limiter를 끈다.
  - `app.shutdown`: bot → HTTP → scheduler 순서는 그대로다. 세 단계가 `shutdownTimeout`(10초) 하나를 나눠 쓴다. 시간이 다 되면 오류를 log로 남기고 다음 단계로 넘어간다.
  - `make restart-app`은 pane을 닫기 전에 :8080 서버에 SIGTERM을 보내고 프로세스가 끝날 때까지(최대 15초) 기다린다. 이전에는 pane 종료(SIGHUP)와 `fuser -k`(SIGKILL)로 죽어서 graceful shutdown이 아예 실행되지 않았다(2026-10-20 이후 "Shutting down" log 없음).
  - interface 3개와 `app_test.go`를 지운다. `app`은 `*bot.Bot`·`*scheduler.Scheduler`·`*bot.SessionFlow`를 직접 갖는다. 대기 동작은 `bot`·`scheduler` 패키지 테스트(`TestStopWaitsForInFlightUpdateHandler`, `TestStopWaitsForRunningJob`)가 보호한다.
- 버린 대안:
  - interface와 순서 테스트 유지: 종료 순서는 어겨도 피해가 작고, 테스트 약 240줄이 검증 대상 약 65줄보다 크다. 정작 필요한 "진행 중 작업 대기"는 보호하지 않았다.
  - 포트 충돌 보장을 구조로 강제(listener를 `initApp`에서 bind): `Run` 첫 줄의 `net.Listen` 순서로 이미 지켜진다. 옮기면 `Run`을 거치지 않은 listener를 닫는 처리가 더 필요하다. 순서는 `Run` 주석과 이 ADR이 기록한다.
  - 단계별 timeout 분리: 사용자 규모에서 handler·job은 보통 수 초 안에 끝난다. 10초 하나로 충분하다.
- 결과:
  - 종료(Ctrl+C, `make restart-app`)가 진행 중 작업만큼 최대 10초 늦어질 수 있다.
  - job이 10초를 넘기면 이전처럼 중간에 끊긴다(job 자체 한도는 10분).
  - polling 버퍼에 들어왔지만 아직 꺼내지 않은 update는 여전히 처리되지 않는다. 단일 사용자 규모라 drain 처리는 두지 않는다.

## ADR-086: 복습(due) 범위는 Study 범위(현재 레벨 ± 1)와 같게 유지한다

- 날짜: 2026-11-09
- 상태: 승인됨 (ADR-050의 due 범위를 재확인)
- 배경:
  - 사용자가 현재 레벨을 N4에서 N3로 바꾸자 메뉴의 복습 개수가 658개에서 255개로 줄었다. due 개수·추가 복습·정규 Quiz due 조회가 모두 `sessionLevelsFor`(현재 레벨 ± 1)로 걸러지기 때문이다.
  - dev DB(user 2006481393): due N3 4 · N4 257 · N5 436 · NZ 200. 범위 밖 due는 출제되지 않으므로 기한이 갱신되지 않고 DB에 남는다.
  - 범위를 없애 보니(전체 레벨 822개) 이미 벗어난 가나(NZ) 복습까지 다시 돌아왔다. 사용자는 벗어난 레벨 구간의 복습은 돌리지 않기로 했다.
- 결정:
  - due 개수·추가 복습·정규 Quiz due의 범위는 Study와 같은 현재 레벨 ± 1로 유지한다. 코드 변경은 없다.
  - 범위 밖 레벨의 due는 의도적으로 제외한다. 진행 기록(`user_question_progress`)은 지우지 않는다. 레벨을 다시 내리면 그대로 돌아온다.
- 버린 대안:
  - 전체 레벨: 벗어난 구간(가나 등)이 간격만 늘어난 채 계속 돌아온다.
  - 현재 레벨에서 2단계 아래까지: N3에서 N5는 남지만, N4에서는 가나가 다시 들어온다. 레벨마다 결과가 달라 기준이 흐려진다.
  - 사용자가 복습 하한 레벨을 직접 지정: 정확하지만 DB 컬럼과 설정 화면이 필요하다.
  - 범위 밖 진행 기록 삭제: 레벨을 내렸을 때 SRS 기록이 사라진다. 제외만으로 충분하다.

## ADR-087: Quiz와 Study의 자료 학습 설정 메뉴를 하나로 통일하고 닫기·돌아가기 버튼을 둔다

- 날짜: 2026-11-09
- 상태: 승인됨 (ADR-051의 "Quiz는 유지 복습·학습 제외 두 선택지" 부분을 대체)
- 배경:
  - 같은 설정인데 화면이 달랐다. Study 카드는 일반 학습·유지 복습·학습 제외 세 선택지와 "← 학습 카드로"가 있었다. Quiz는 두 선택지만 새 메시지로 보여 주고, 고르면 버튼 없는 확인 문구로 바뀌었다.
  - Quiz 메뉴에는 취소나 닫기 수단이 없었고, 처리 코드도 두 벌이었다.
- 결정:
  - 메뉴 문구와 버튼 구성은 `materialPreferenceMenu` 하나로 만든다. 일반 학습·유지 복습·학습 제외 세 줄에 현재 값은 ✓로 표시하고, 마지막 줄에 이동 버튼 하나를 둔다. 선택하면 같은 메시지에서 메뉴를 다시 그린다.
  - Quiz 메뉴는 계속 별도 메시지로 띄운다. 문제 메시지의 답안 버튼을 지키기 위해서다. 마지막 줄은 "✕ 닫기"이며, `q:{sid}:policy:{qid}:close`가 메뉴 메시지만 지운다. 닫기는 세션을 읽지 않으므로 Quiz가 끝난 뒤에도 동작한다.
  - Study 메뉴의 마지막 줄은 기존 "← 학습 카드로"를 그대로 쓴다.
  - Quiz에서도 일반 학습을 고를 수 있다(저장 행 삭제).
- 버린 대안:
  - Quiz 메뉴를 문제 메시지 안에 띄우고 "← 문제로" 버튼 두기: Study와 완전히 같아지지만, 문제를 다시 그리는 경로가 답안 상태마다 달라 변경 범위가 크다.
- 결과:
  - 저장 실패는 Quiz에서도 Study와 같은 callback alert로 알린다(이전에는 새 메시지).
  - 이미 보낸 옛 버튼 `q:{sid}:exclude:{qid}`는 계속 같은 메뉴를 연다.

## ADR-088: 발음 부품이 뜻도 함께 주는 한자(亦聲)는 `meaning_sound` 역할로 표시한다

- 날짜: 2026-11-17
- 상태: 승인됨. [ADR-080](ADR_from_61_to_80.md#adr-080-한자-해설은-각-부품이-그-한자에서-무슨-뜻발음으로-쓰이는지를-보여-주고-원본을-scriptskanji_notesjson-하나로-둔다)의 버린 대안 "발음 부품에 `gloss_ko` 붙이기"를 근거가 있는 부품에 한해 다시 연다. ADR-080 workthrough의 "亦聲은 형성으로 둔다. 설명이 발음 부품의 뜻을 써야만 성립하면 회의로 둔다(酒, 墨)" 규칙을 대체한다.
- 배경:
  - 부품 역할이 `meaning`·`sound`·`form` 셋뿐이라, 뜻과 발음을 함께 맡는 부품(婚의 昏: 저물녘에 혼례를 치름 + コン)을 표현할 수 없었다.
  - 그래서 해설은 발음 부품의 뜻을 쓰는데 화면은 "발음"만 보여 주는 note가 있었다(姓, 返, 政, 忘 등). 酒·墨은 이 문제를 피하려고 회의(`compound`)로 두었다.
- 결정:
  - 부품 역할에 `meaning_sound`를 추가한다. 형성(`phono_semantic`) note의 발음 부품 하나에만 쓴다. `gloss_ko`(이 한자에서의 뜻)가 필수이고, `hun_eum`·`on`은 `sound`와 같은 규칙을 따른다.
  - 화면: `昏(어두울 혼 · 저물녘 · コン · 뜻+발음)`. 순서는 훈음 · 뜻 · 음독 · 이름표다.
  - 검증: note 하나에 `sound`와 `meaning_sound`를 합쳐 최대 하나다. `meaning_sound`는 `gloss_ko`가 있어야 하고, `sound`는 없어야 한다. 형성이 아닌 note에는 둘 다 올 수 없다.
  - 분류 기준: 아래 근거 중 하나가 있고, 현대 자료(Wiktionary 자원 설명)와 충돌하지 않을 때만 바꾼다.
    - 說文이 "X亦聲"이라고 적었다.
    - 說文이 회의(从A从B)로 풀었고 段注가 亦聲을 더했다.
    - 발음 부품이 그 한자의 원래 글자다(累増字: 然→燃, 云→雲). 說文의 부품 풀이나 현대 자료가 이를 밝힌다.
  - 발음 부품에 독립된 뜻이 있다는 사실만으로는 바꾸지 않는다. 段注의 일반론("形聲包會意")이나 소리가 같은 말로 뜻을 푼 것(聲訓)만으로도 바꾸지 않는다.
- 버린 대안:
  - 부품 역할을 배열로 바꾸기(`roles: [meaning, sound]`): 1,135개 note와 payload 전체를 옮겨야 하는데, 얻는 표현력은 `meaning_sound` 하나와 같다.
  - `sound` 부품에도 `gloss_ko` 허용: ADR-080이 막은 "엉뚱한 회의로 읽힘" 문제가 역할 표시 없이 되살아난다.
  - 새 note type(회의 겸 형성): 어느 부품이 뜻과 발음을 겸하는지 표시할 수 없다.
- 결과:
  - 1,135개 중 후보 122자를 검토해 47자를 `meaning_sound`로 바꿨다. 酒·墨은 `phono_semantic`으로 되돌렸다. 근거와 보류 목록은 [workthrough](../workthrough/2611/2611171500_kanji_meaning_sound.md)에 있다.
  - 근거가 부족한 후보는 기존 분류를 유지했다(貧, 構, 泳, 持 등).
