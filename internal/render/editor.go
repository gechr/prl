package render

import "github.com/gechr/primer/input"

func EditorStyles() input.EditorStyles {
	return input.EditorStyles{
		BlurredText: styleSubtle,
		Counter:     styleSubtle,
		Dirty:       styleDirty.Bold(true),
		DimLabel:    styleSubtle,
		FocusedText: StyleOK,
		Header:      StyleHeading.Bold(true),
		HelpKey:     styleHelpKeyDim,
		HelpText:    styleSubtle,
		Label:       StyleLabel.Bold(true),
	}
}
