// Vendor portal's category picker (Business profile page + registration
// wizard). The canonical taxonomy (ids/labels/segments) now lives in
// @spotto/shared's vendor-categories.ts — this file just resolves each
// category's icon *name* to a real lucide-react component, since the
// shared package has no UI-framework dependency.
import {
  Anchor, Backpack, Banknote, Building2, Car, ChefHat, Coffee, Compass, Droplets, Dumbbell, Film, Fuel, Hammer, PartyPopper, PawPrint, Ship, Waves,
  Gem, GlassWater, Home, Image, Key, Landmark, Library, Mail, Martini, Mic,
  Music, Package, Pill, Plane, Scissors, Shirt, ShoppingBag, ShoppingCart,
  Sparkles, SquareParking, Stethoscope, Store, Ticket, TreePine, Trophy,
  Truck, Tv, UtensilsCrossed, WashingMachine, Wine, Zap, LucideIcon,
} from 'lucide-react';
import {
  VendorCategory, VENDOR_SEGMENTS, VENDOR_CATEGORIES,
  categoryById, categoriesByIds, categoriesBySegment, categoriesForSegmentAndKind,
  isExperienceCategory, normalizeCategories, onboardableCategories, segmentsForKind,
} from '@spotto/shared';

export type { VendorCategory };
export {
  VENDOR_SEGMENTS, VENDOR_CATEGORIES, categoryById, categoriesByIds,
  categoriesBySegment, categoriesForSegmentAndKind, isExperienceCategory,
  normalizeCategories, onboardableCategories, segmentsForKind,
};

/** Re-export under the old name for existing call sites during rollout. */
export const BUSINESS_CATEGORIES = onboardableCategories();

const ICON_COMPONENTS: Record<string, LucideIcon> = {
  Anchor, Backpack, ChefHat, Compass, Hammer, PartyPopper, PawPrint, Ship, Waves,
  Banknote, Building2, Car, Coffee, Droplets, Dumbbell, Film, Fuel, Gem,
  GlassWater, Home, Image, Key, Landmark, Library, Mail, Martini, Mic,
  Music, Package, Pill, Plane, Scissors, Shirt, ShoppingBag, ShoppingCart,
  Sparkles, SquareParking, Stethoscope, Store, Ticket, TreePine, Trophy,
  Truck, Tv, UtensilsCrossed, WashingMachine, Wine, Zap,
};

/** Resolves a category's icon name to its lucide-react component, falling
 * back to a generic icon for anything unrecognized. */
export function categoryIconComponent(category: VendorCategory): LucideIcon {
  return ICON_COMPONENTS[category.icon] ?? Compass;
}

/** Now a plain id comparison — categories are canonical ids after the
 * taxonomy redesign, no more label/case tolerance needed. */
export function isSelectedCategory(current: string | undefined, t: VendorCategory) {
  return (current ?? '').toLowerCase().trim() === t.id.toLowerCase();
}
