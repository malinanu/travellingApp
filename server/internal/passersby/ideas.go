package passersby

// DefaultIdeas are the offer ideas a fresh install starts with. Admins edit
// them on the Passers-by page. Tags are Core Engine tag slugs (migration
// 186); For is a vendor segment or category id, "" for any business.
func DefaultIdeas() []Idea {
	return []Idea{
		// Food and drink
		{Tag: "specialty-coffee", For: "food_and_drink", Text: "A free extra shot or a pastry with any coffee for {type} travellers"},
		{Tag: "ceylon-tea", For: "food_and_drink", Text: "A tea tasting flight, or a free refill of Ceylon tea with any cake"},
		{Tag: "bakery-pastry", For: "food_and_drink", Text: "A free mini pastry with any drink before 11am"},
		{Tag: "street-food", For: "food_and_drink", Text: "A short-eats combo with a drink at a set price"},
		{Tag: "sri-lankan-local", For: "food_and_drink", Text: "A taster plate of three local dishes for first-time visitors"},
		{Tag: "rice-and-curry", For: "food_and_drink", Text: "Rice and curry with a free extra curry of the day"},
		{Tag: "hoppers-kottu", For: "food_and_drink", Text: "A free egg hopper with any kottu order"},
		{Tag: "seafood", For: "food_and_drink", Text: "Catch of the day with a free side, for tables seated before 7pm"},
		{Tag: "vegan", For: "food_and_drink", Text: "A free plant-based dessert or smoothie with any main"},
		{Tag: "vegetarian", For: "food_and_drink", Text: "A free vegetarian side with any main"},
		{Tag: "craft-cocktails", For: "food_and_drink", Text: "A sundowner hour: two arrack cocktails for the price of one"},
		{Tag: "nightlife", For: "food_and_drink", Text: "Free entry or a welcome drink before 10pm"},
		{Tag: "beach-lounging", For: "food_and_drink", Text: "A cold drink and a free sunbed while you stay"},
		{Tag: "sunset-spot", For: "food_and_drink", Text: "A sunset drink deal in the hour before sunset"},
		{Tag: "surf", For: "food_and_drink", Text: "A post-surf breakfast or smoothie bowl at a set price before 10am"},
		{Tag: "coworking", For: "food_and_drink", Text: "A coffee and free Wi-Fi for two hours, with a plug at the table"},
		{Tag: "productive", For: "food_and_drink", Text: "A work-from-here deal: unlimited tea or coffee for the morning"},
		{Tag: "family-friendly", For: "food_and_drink", Text: "A free kids' drink or dessert with every adult main"},
		{Tag: "romantic", For: "food_and_drink", Text: "A free dessert to share for couples at dinner"},
		{Tag: "fine-dining", For: "food_and_drink", Text: "A complimentary amuse-bouche or glass of bubbly with the tasting menu"},
		{Tag: "backpacker", For: "food_and_drink", Text: "A budget meal and drink combo under a set price"},
		{Tag: "yoga-wellness", For: "food_and_drink", Text: "A free fresh juice with any healthy bowl"},
		{Tag: "", For: "food_and_drink", Text: "A small welcome treat, like a free drink or dessert, for {type} travellers"},
		// Things to do
		{Tag: "surf", For: "things_to_do", Text: "A free board rental hour with any lesson"},
		{Tag: "diving-snorkeling", For: "things_to_do", Text: "Free snorkel gear hire with any boat trip"},
		{Tag: "hiking", For: "things_to_do", Text: "A free water bottle or snack pack with any guided walk"},
		{Tag: "safari", For: "things_to_do", Text: "An early-bird discount on the first safari jeep of the day"},
		{Tag: "heritage-temple", For: "things_to_do", Text: "A free short guided intro for groups of two or more"},
		{Tag: "yoga-wellness", For: "things_to_do", Text: "A first class free, or 20% off a first treatment"},
		{Tag: "cooking-class", For: "things_to_do", Text: "A free spice pack to take home after a class"},
		{Tag: "kayaking-sup", For: "things_to_do", Text: "Extra half hour free on any kayak or SUP hire"},
		{Tag: "family-friendly", For: "things_to_do", Text: "Kids go free with two paying adults"},
		{Tag: "", For: "things_to_do", Text: "A small first-visit discount for {type} travellers"},
		// Shopping
		{Tag: "ceylon-tea", For: "shopping", Text: "A free tea sample pack with any purchase"},
		{Tag: "luxury", For: "shopping", Text: "Free gift wrapping and delivery to their hotel"},
		{Tag: "backpacker", For: "shopping", Text: "10% off for travellers who show the offer in the app"},
		{Tag: "", For: "shopping", Text: "A small gift with any purchase for {type} travellers"},
		// Services
		{Tag: "scooter-rental", For: "services", Text: "A free helmet and a full tank on rentals of two days or more"},
		{Tag: "yoga-wellness", For: "services", Text: "20% off a first massage or treatment"},
		{Tag: "", For: "services", Text: "A first-visit discount for {type} travellers"},
		// Anything else
		{Tag: "", For: "", Text: "A small welcome offer for {type} travellers"},
	}
}
