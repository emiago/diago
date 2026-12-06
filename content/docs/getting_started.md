---
# title: Getting started
weight: 5
---

## Getting started

As showcase, code below is only needed to start serving Calls.
In this example Call will be answered and played some audio.

For testing you can use [gophone CLI sofpthone](https://github.com/emiago/gophone) built with same libraries or 
any other SIP softphone.

## Echo test app

Copy audio file from library `testdata/files/demo-echotest.wav`
or change to whatever you want

```go
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"github.com/emiago/diago"
	"github.com/emiago/sipgo"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	ua, _ := sipgo.NewUA()
	dg := diago.NewDiago(ua)

	err := dg.Serve(ctx, func(inDialog *diago.DialogServerSession) {
		inDialog.Trying()                                  // 100 Trying
		med, err := inDialog.Answer(diago.AnswerOptions{}) // Answer - 200 OK SDP
		if err != nil {
			fmt.Println("Failed to answer", err)
			return
		}

		// Make sure file below exists in work dir
		playfile, err := os.Open("demo-echotest.wav")
		if err != nil {
			fmt.Println("Failed to open file", err)
			return
		}
		defer playfile.Close()

		// Create playback and play file.
		pb, _ := med.PlaybackCreate()
		if _, err := pb.Play(playfile, "audio/wav"); err != nil {
			fmt.Println("Playing failed", err)
		}
	})
	if err != nil {
		fmt.Println("Serve failed", err)
	}
}
```


Dial in with softphone on `127.0.0.1:5060` and you should here audio playing.

With gophone:
```
gophone dial -media=speaker sip:111@127.0.0.1
```